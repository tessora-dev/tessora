package store

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"time"

	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/registry"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func upgradeAction(a string) bool {
	switch a {
	case "stopTraffic", "setTraffic", "planUpgrade", "scanUpgrade", "upgradeStatus", "takeOverUpgrade", "autoUpgrade", "drainUpgrade", "advanceUpgrade", "pauseUpgrade", "resumeUpgrade", "finishUpgrade", "abortUpgrade", "reopenUpgrade":
		return true
	}
	return false
}

// Take the same admission lock as activeRelease. Automatic segmentation
// normally bypasses retirement, but must not escape a frozen roster.
func draining(ctx context.Context, tx pgx.Tx, p Principal, id string) (bool, error) {
	// A scheduler can already own the run row, which the drain needs for
	// its roster FK. Never queue behind the drain with that row locked.
	var held bool
	if err := tx.QueryRow(ctx, "SELECT pg_try_advisory_xact_lock_shared(hashtextextended($1,1))", p.Tenant+"/"+p.Namespace+"/release/"+id).Scan(&held); err != nil || !held {
		return true, err
	}
	var stop bool
	err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT FROM wf.upgrade_job WHERE tenant=$1 AND ns=$2 AND source=$3 AND phase IN ('draining','paused','finished'))", p.Tenant, p.Namespace, id).Scan(&stop)
	return stop, err
}

type upgradeJob struct {
	background                                bool
	pairs                                     map[string]string
	id, source, destination, reference, phase string
}

// A plan is advisory. Repeat this statement after closing admission to
// include every root committed between the initial preview and the drain.
func (j upgradeJob) collect(ctx context.Context, tx pgx.Tx, p Principal) (int64, error) {
	tag, e := tx.Exec(ctx, `INSERT INTO wf.upgrade_item(tenant,ns,job,run_id)
 SELECT tenant,ns,$3,id FROM wf.runs r WHERE tenant=$1 AND ns=$2 AND release_id=$4
 AND NOT service_run AND state IN ('RUNNING','WAITING','PAUSING','PAUSED','COMPENSATING','INCIDENT')
 AND NOT EXISTS(SELECT FROM wf.children c WHERE c.tenant=$1 AND c.ns=$2 AND c.child_id=r.id)
 ON CONFLICT DO NOTHING`, p.Tenant, p.Namespace, j.id, j.source)
	return tag.RowsAffected(), e
}

func (db Store) upgrade(ctx context.Context, tx pgx.Tx, i identity, anchor, key string, cmd RecoveryCommand) (any, error) {
	p := i.Principal
	t, n := p.Tenant, p.Namespace
	src, _ := registry.Digest([]string{"recoverWorkflow", p.Actor, anchor})
	digest, e := registry.Digest(cmd)
	if e != nil {
		return nil, kernel.ErrInput
	}
	if cmd.Action != "upgradeStatus" {
		// Serialize a lost-response replay before consulting the current phase.
		if e = lockOps(ctx, tx, p, "upgrade/"+src+"/"+key, true); e != nil {
			return nil, e
		}
		var old string
		var out json.RawMessage
		e = tx.QueryRow(ctx, "SELECT digest,disposition FROM wf.inbox WHERE tenant=$1 AND ns=$2 AND source=$3 AND id=$4", t, n, src, key).Scan(&old, &out)
		if e == nil {
			if old != digest {
				return nil, ErrReused
			}
			return out, nil
		}
		if e != pgx.ErrNoRows {
			return nil, e
		}
	}
	j := upgradeJob{id: cmd.Job}
	out := Object{"action": cmd.Action}
	if cmd.Action == "planUpgrade" {
		j.id, j.destination, j.reference, j.phase = db.ID(), cmd.Release, cmd.Reference, "planned"
		e = tx.QueryRow(ctx, "SELECT release_id FROM wf.runs WHERE tenant=$1 AND ns=$2 AND id=$3", t, n, anchor).Scan(&j.source)
		if e != nil {
			return nil, e
		}
		if j.destination == j.source {
			return nil, kernel.ErrConflict
		}
		old, err := db.loadPlan(ctx, tx, p, j.source)
		if err != nil {
			return nil, err
		}
		next, err := db.loadPlan(ctx, tx, p, j.destination)
		if err != nil {
			return nil, err
		}
		out["issues"] = old.UpgradeBaseline(next)
		_, e = tx.Exec(ctx, `INSERT INTO wf.upgrade_job(tenant,ns,id,anchor,source,destination,creator,reference,phase)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,'planned')`, t, n, j.id, anchor, j.source, j.destination, p.Actor, j.reference)
		if e != nil {
			return nil, e
		}
		out["added"], e = j.collect(ctx, tx, p)
	} else {
		e = tx.QueryRow(ctx, `SELECT source,destination,reference,phase FROM wf.upgrade_job WHERE tenant=$1 AND ns=$2 AND id=$3 AND anchor=$4 FOR UPDATE`, t, n, j.id, anchor).Scan(&j.source, &j.destination, &j.reference, &j.phase)
		if e != nil {
			return nil, e
		}
		var automatic, manual, revoked bool
		if e = tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM wf.upgrade_auto WHERE tenant=$1 AND ns=$2 AND job=$3),
 EXISTS(SELECT FROM wf.upgrade_log WHERE tenant=$1 AND ns=$2 AND job=$3 AND action='takeOverUpgrade'),
 EXISTS(SELECT FROM wf.upgrade_auto WHERE tenant=$1 AND ns=$2 AND job=$3 AND reason='operator_revoked')`, t, n, j.id).Scan(&automatic, &manual, &revoked); e != nil {
			return nil, e
		}
		if automatic && !manual {
			if revoked && cmd.Action == "resumeUpgrade" {
				return nil, kernel.ErrConflict
			}
			switch cmd.Action {
			case "scanUpgrade", "advanceUpgrade", "finishUpgrade", "drainUpgrade", "autoUpgrade":
				return nil, kernel.ErrConflict
			}
		}
		switch cmd.Action {
		case "stopTraffic":
			e = j.stopTraffic(ctx, tx, p)
		case "setTraffic":
			if automatic && !manual {
				return nil, kernel.ErrConflict
			}
			e = db.setTraffic(ctx, tx, p, j, cmd, out)
		case "takeOverUpgrade":
			if !automatic || manual || (j.phase != "paused" && j.phase != "planned" && j.phase != "draining") {
				return nil, kernel.ErrConflict
			}
			// The immutable takeover log and this stop are committed together.
			// Preserve the phase, in particular the admission fence during a pause.
			_, e = tx.Exec(ctx, "UPDATE wf.upgrade_auto SET due_at='infinity',reason='manual' WHERE tenant=$1 AND ns=$2 AND job=$3", t, n, j.id)
		case "autoUpgrade":
			if automatic || j.phase != "planned" {
				return nil, kernel.ErrConflict
			}
			if e = db.enableAuto(ctx, tx, i, &j, out); e != nil {
				return nil, e
			}
		case "upgradeStatus":
			page, err := j.page(ctx, tx, p, cmd)
			if err == nil && automatic {
				err = j.autoStatus(ctx, tx, p, page)
			}
			if err == nil {
				err = j.trafficStatus(ctx, tx, p, page)
			}
			return page, err
		case "scanUpgrade", "advanceUpgrade":
			if j.phase != "draining" && !(j.phase == "planned" && cmd.Action == "scanUpgrade") {
				return nil, kernel.ErrConflict
			}
			e = db.upgradeBatch(ctx, tx, p, j, cmd, out)
		default:
			if cmd.Action == "drainUpgrade" {
				if err := db.compatible(ctx, tx, p, j); err != nil {
					return nil, err
				}
			}
			e = j.change(ctx, tx, p, cmd.Action, out)
			if e == nil && automatic && !manual {
				_, e = tx.Exec(ctx, "UPDATE wf.upgrade_auto SET due_at=CASE WHEN $4::text='draining' THEN clock_timestamp() ELSE 'infinity'::timestamptz END WHERE tenant=$1 AND ns=$2 AND job=$3", t, n, j.id, j.phase)
			}
		}
	}
	if e != nil {
		return nil, e
	}
	out["job"], out["phase"] = j.id, j.phase
	_, e = tx.Exec(ctx, `INSERT INTO wf.upgrade_log(tenant,ns,job,id,actor,action,result) VALUES($1,$2,$3,$4,$5,$6,$7)`, t, n, j.id, db.ID(), p.Actor, cmd.Action, j.phase)
	if e != nil {
		return nil, e
	}
	_, e = tx.Exec(ctx, "INSERT INTO wf.inbox(tenant,ns,source,id,digest,disposition) VALUES($1,$2,$3,$4,$5,$6)", t, n, src, key, digest, out)
	return out, e
}

func (j *upgradeJob) change(ctx context.Context, tx pgx.Tx, p Principal, a string, out Object) error {
	t, n := p.Tenant, p.Namespace
	if a == "abortUpgrade" || a == "reopenUpgrade" {
		if e := lockOps(ctx, tx, p, "traffic/"+j.id, true); e != nil {
			return e
		}
	}
	switch {
	case a == "drainUpgrade" && j.phase == "planned":
		if err := j.canDrainTraffic(ctx, tx, p); err != nil {
			return err
		}
		// Never wait on a starter that already owns a shared dependency lock.
		var held bool
		if e := tx.QueryRow(ctx, "SELECT pg_try_advisory_xact_lock(hashtextextended($1,1))", t+"/"+n+"/release/"+j.source).Scan(&held); e != nil {
			return e
		}
		if !held {
			return kernel.ErrConflict
		}
		if err := protectTraffic(ctx, tx, p, j.source, j.id); err != nil {
			return err
		}
		var other bool
		if e := tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM wf.upgrade_job j JOIN wf.upgrade_auto a
 ON (a.tenant,a.ns,a.job)=(j.tenant,j.ns,j.id) WHERE j.tenant=$1 AND j.ns=$2 AND j.source=$3 AND j.phase='planned' AND j.id<>$4)`, t, n, j.source, j.id).Scan(&other); e != nil {
			return e
		}
		if other {
			return kernel.ErrConflict
		}
		if stop, e := draining(ctx, tx, p, j.source); e != nil {
			return e
		} else if stop {
			return kernel.ErrConflict
		}
		if e := activeRelease(ctx, tx, p, j.destination); e != nil {
			return e
		}
		var ready bool
		if e := tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM wf.upgrade_item WHERE tenant=$1 AND ns=$2 AND job=$3 AND (result='ready' OR issues=ARRAY['not_waiting'] OR issues=ARRAY['unsafe_checkpoint']))
 AND NOT EXISTS(SELECT FROM wf.upgrade_item WHERE tenant=$1 AND ns=$2 AND job=$3 AND result='pending')`, t, n, j.id).Scan(&ready); e != nil {
			return e
		}
		if !ready {
			return kernel.ErrConflict
		}
		added, e := j.collect(ctx, tx, p)
		if e != nil {
			return e
		}
		out["added"] = added
		j.phase = "draining"
	case a == "pauseUpgrade" && j.phase == "draining":
		j.phase = "paused"
	case a == "resumeUpgrade" && j.phase == "paused":
		j.phase = "draining"
	case a == "reopenUpgrade" && j.phase == "finished":
		j.phase = "reopened"
	case a == "abortUpgrade" && (j.phase == "planned" || j.phase == "paused" || j.phase == "draining"):
		j.phase = "aborted"
	case a == "finishUpgrade" && j.phase == "draining":
		var incomplete bool
		if e := tx.QueryRow(ctx, "SELECT EXISTS(SELECT FROM wf.upgrade_item WHERE tenant=$1 AND ns=$2 AND job=$3 AND result NOT IN ('migrated','settled'))", t, n, j.id).Scan(&incomplete); e != nil {
			return e
		}
		if incomplete {
			return kernel.ErrConflict
		}
		j.phase = "finished"
	default:
		return kernel.ErrConflict
	}
	_, e := tx.Exec(ctx, "UPDATE wf.upgrade_job SET phase=$4 WHERE tenant=$1 AND ns=$2 AND id=$3", t, n, j.id, j.phase)
	return e
}

type upgradeItem struct {
	Run       string     `json:"run"`
	Revision  int        `json:"revision"`
	Result    string     `json:"result"`
	Issues    []string   `json:"issues"`
	Successor *string    `json:"successor,omitempty"`
	Actor     *string    `json:"actor,omitempty"`
	At        *time.Time `json:"at,omitempty"`
}

func (j upgradeJob) page(ctx context.Context, tx pgx.Tx, p Principal, cmd RecoveryCommand) (Object, error) {
	rows, e := tx.Query(ctx, `SELECT i.run_id,coalesce(i.revision,0),i.result,i.issues,i.successor,i.actor,i.checked_at
 FROM wf.upgrade_item i JOIN wf.history h USING(tenant,ns,run_id)
 WHERE i.tenant=$1 AND i.ns=$2 AND i.job=$3 AND i.run_id>$4 AND h.sequence=1 AND (`+initiatorSQL+`)<>$5
 ORDER BY i.run_id LIMIT $6`, p.Tenant, p.Namespace, j.id, cmd.After, p.Actor, cmd.Limit+1)
	if e != nil {
		return nil, e
	}
	items, e := pgx.CollectRows(rows, pgx.RowToStructByPos[upgradeItem])
	if e != nil {
		return nil, e
	}
	out := Object{"job": j.id, "phase": j.phase, "source": j.source, "destination": j.destination, "reference": j.reference}
	if len(items) > cmd.Limit {
		items = items[:cmd.Limit]
		out["after"] = items[len(items)-1].Run
	}
	var totals map[string]int
	if e = tx.QueryRow(ctx, `SELECT coalesce(jsonb_object_agg(result,n),'{}'::jsonb)
 FROM (SELECT result,count(*) n FROM wf.upgrade_item WHERE tenant=$1 AND ns=$2 AND job=$3 GROUP BY result) counts`, p.Tenant, p.Namespace, j.id).Scan(&totals); e != nil {
		return nil, e
	}
	out["totals"] = totals
	out["items"] = items
	return out, nil
}

// The job lock serializes operators. A failed probe rolls back to its
// savepoint. A storage failure rolls back the entire bounded transaction,
// including successor creation, command receipt and progress.
func (db Store) upgradeBatch(ctx context.Context, tx pgx.Tx, p Principal, j upgradeJob, cmd RecoveryCommand, out Object) error {
	apply := cmd.Action == "advanceUpgrade"
	// Only explicitly promoted pairs can change a future child pin. Recheck
	// the graph and all dependency pins before every batch, including retries.
	var approved map[string]string
	err := tx.QueryRow(ctx, `SELECT pairs FROM (SELECT percent,pairs FROM wf.upgrade_traffic WHERE tenant=$1 AND ns=$2 AND job=$3 ORDER BY revision DESC LIMIT 1) t WHERE percent=100`, p.Tenant, p.Namespace, j.id).Scan(&approved)
	if err != nil && err != pgx.ErrNoRows {
		return err
	}
	if err == nil {
		verified, e := db.trafficPairs(ctx, tx, p, j)
		if e != nil {
			return e
		}
		if !maps.Equal(verified, approved) {
			return ErrEvidence
		}
		j.pairs = verified
	}
	selection := "result IN ('pending','blocked') ORDER BY checked_at NULLS FIRST,run_id"
	if apply {
		selection = "result='ready' ORDER BY checked_at,run_id"
	}
	// Project only a negative decision from an unlocked row. A move or
	// terminal decision always re-reads the evidence under a run lock.
	rows, e := tx.Query(ctx, `WITH work AS MATERIALIZED (
 SELECT run_id,coalesce(revision,0) prior FROM wf.upgrade_item WHERE tenant=$1 AND ns=$2 AND job=$3 AND `+selection+` LIMIT $4)
 SELECT run_id,prior,r.revision,r.state FROM work JOIN wf.runs r ON r.tenant=$1 AND r.ns=$2 AND r.id=work.run_id ORDER BY run_id`, p.Tenant, p.Namespace, j.id, cmd.Limit)
	if e != nil {
		return e
	}
	type candidate struct {
		Run      string
		Revision int
		Current  int
		State    string
	}
	batch, e := pgx.CollectRows(rows, pgx.RowToStructByPos[candidate])
	if e != nil {
		return e
	}
	action := cmd.Action
	if j.background {
		action = "autoScan"
		if apply {
			action = "autoAdvance"
		}
	}
	counts := map[string]int{}
	writes := new(pgx.Batch)
	for _, b := range batch {
		item := upgradeItem{Run: b.Run, Revision: b.Revision, Result: "blocked", Issues: []string{}}
		switch b.State {
		case "RUNNING", "PAUSED", "PAUSING", "INCIDENT", "COMPENSATING":
			item.Revision = b.Current
			item.Issues = []string{"not_waiting"}
		default:
			if err := db.probeUpgrade(ctx, tx, p, j, &item, apply); err != nil {
				return err
			}
		}
		writes.Queue(`WITH saved AS (
 UPDATE wf.upgrade_item SET revision=$5,successor=$6,issues=$7,result=$8,checked_at=clock_timestamp(),actor=$9
 WHERE tenant=$1 AND ns=$2 AND job=$3 AND run_id=$4
 RETURNING tenant,ns,job,actor,run_id,revision,successor,result,issues,checked_at)
 INSERT INTO wf.upgrade_log(tenant,ns,job,id,actor,action,run_id,revision,successor,result,issues,at)
 SELECT tenant,ns,job,$10,actor,$11,run_id,revision,successor,result,issues,checked_at FROM saved`,
			p.Tenant, p.Namespace, j.id, b.Run, item.Revision, item.Successor, item.Issues, item.Result, p.Actor, db.ID(), action)
		counts[item.Result]++
	}
	if len(batch) > 0 {
		results := tx.SendBatch(ctx, writes)
		defer results.Close()
		for range batch {
			tag, err := results.Exec()
			if err != nil {
				return err
			}
			if tag.RowsAffected() != 1 {
				return ErrEvidence
			}
		}
		if err := results.Close(); err != nil {
			return err
		}
	}
	out["checked"], out["ready"], out["blocked"], out["moved"], out["settled"] = len(batch), counts["ready"], counts["blocked"], counts["migrated"], counts["settled"]
	return nil
}

func (db Store) probeUpgrade(ctx context.Context, tx pgx.Tx, p Principal, j upgradeJob, item *upgradeItem, apply bool) error {
	sp, e := tx.Begin(ctx)
	if e != nil {
		return e
	}
	e = db.upgradeOne(ctx, sp, p, j, item, apply)
	if e == nil && item.Result == "migrated" {
		if e = sp.Commit(ctx); e != nil {
			return e
		}
	} else {
		if rollback := sp.Rollback(ctx); rollback != nil {
			return rollback
		}
		switch e {
		case nil:
		case kernel.ErrConflict:
			item.Issues = []string{"unsafe_checkpoint"}
		case ErrEvidence, pgx.ErrNoRows:
			item.Issues = []string{"evidence"}
		case kernel.ErrInput, ErrDenied, ErrHidden:
			item.Issues = []string{"ineligible"}
		default:
			// The savepoint has rolled this root back. Rotate a contended
			// item behind its peers. Infrastructure errors still fail the batch.
			var pg *pgconn.PgError
			if !j.background || !errors.As(e, &pg) || pg.Code != "55P03" {
				return e
			}
			item.Issues = []string{"lock_timeout"}
			item.Successor = nil
			item.Result = "blocked"
		}
	}
	return nil
}

func (db Store) upgradeOne(ctx context.Context, tx pgx.Tx, p Principal, j upgradeJob, item *upgradeItem, apply bool) error {
	var owner string
	e := tx.QueryRow(ctx, `SELECT `+initiatorSQL+` FROM wf.history h WHERE tenant=$1 AND ns=$2 AND run_id=$3 AND sequence=1`, p.Tenant, p.Namespace, item.Run).Scan(&owner)
	if e != nil {
		return e
	}
	if owner == "" || owner == p.Actor {
		return ErrDenied
	}
	// Avoid a hot or paused row monopolizing a batch.
	var state string
	e = tx.QueryRow(ctx, `SELECT state FROM wf.runs WHERE tenant=$1 AND ns=$2 AND id=$3 AND release_id=$4 AND NOT service_run FOR UPDATE SKIP LOCKED`, p.Tenant, p.Namespace, item.Run, j.source).Scan(&state)
	if e == pgx.ErrNoRows {
		item.Issues = []string{"unavailable"}
		return nil
	}
	if e != nil {
		return e
	}
	// Busy roots do not require materializing a snapshot. They must
	// reach a safe wait before they can receive a positive preview.
	switch state {
	case "RUNNING", "PAUSED", "PAUSING", "INCIDENT", "COMPENSATING":
		item.Issues = []string{"not_waiting"}
		return nil
	}
	r, e := lockState(ctx, tx, p, item.Run, cutHistory)
	if e != nil {
		return e
	}
	previous := item.Revision
	item.Revision = r.revision
	s := r.state
	if state != s.Status {
		return ErrEvidence
	}
	if s.Service != "" || r.release != j.source {
		return ErrDenied
	}
	if finalRoot(s) || s.Status == "CONTINUED" || (s.Status == "FAILED" && len(s.Undo) == 0) {
		item.Result = "settled"
		return nil
	}
	if apply && previous != r.revision {
		item.Issues = []string{"stale_revision"}
		return nil
	}
	if s.Pending == "" || !s.Waiting(s.Pending) {
		item.Issues = []string{"not_waiting"}
		return nil
	}
	old, e := db.loadPlan(ctx, tx, p, j.source)
	if e != nil {
		return e
	}
	next, e := db.loadPlan(ctx, tx, p, j.destination)
	if e != nil {
		return e
	}
	if issues := old.CoordinatedIssues(next, s.Visits[s.Pending].Node, s.Counts(), j.pairs); len(issues) != 0 {
		item.Issues = issues
		return nil
	}
	id, e := db.checkpointWithPairs(ctx, tx, p, item.Run, owner, r, j.pairs, RecoveryCommand{Action: "migrate", Target: s.Pending, Revision: r.revision, Release: j.destination, Reference: j.reference, Reason: "version_upgrade"})
	if e != nil {
		return e
	}
	if id == "" {
		return ErrEvidence
	}
	if apply {
		item.Successor = &id
		item.Result = "migrated"
	} else {
		item.Result = "ready"
	}
	return nil
}
