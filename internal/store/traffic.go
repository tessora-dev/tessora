package store

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"maps"
	"slices"

	"example.com/tessora/internal/compiler"
	"example.com/tessora/internal/kernel"
	"github.com/jackc/pgx/v5"
)

// Validate both complete admission trees and a single, consistent replacement
// for every shared dependency. Never resolve an edge by workflow name.
func (db Store) trafficPairs(ctx context.Context, tx pgx.Tx, p Principal, j upgradeJob) (map[string]string, error) {
	old, err := db.loadPlan(ctx, tx, p, j.source)
	if err != nil {
		return nil, err
	}
	next, err := db.loadPlan(ctx, tx, p, j.destination)
	if err != nil {
		return nil, err
	}
	for _, plan := range []*compiler.Plan{old, next} {
		if err = db.admitTree(ctx, tx, p, plan); err != nil {
			return nil, err
		}
	}
	pairs, reverse := map[string]string{}, map[string]string{}
	var walk func(*compiler.Plan, *compiler.Plan) error
	walk = func(a, b *compiler.Plan) error {
		from, to := a.Digest(), b.Digest()
		if prior, ok := pairs[from]; ok {
			if prior != to {
				return kernel.ErrConflict
			}
			return nil
		}
		if _, ok := reverse[to]; ok {
			return kernel.ErrConflict
		}
		pairs[from], reverse[to] = to, from
		var edges map[string]string
		if from == to {
			edges = map[string]string{}
			for pin := range a.Dependencies() {
				edges[pin] = pin
			}
		} else {
			var issues []string
			edges, issues = a.UpgradePairs(b)
			if len(issues) != 0 {
				return kernel.ErrConflict
			}
		}
		for _, pin := range slices.Sorted(maps.Keys(edges)) {
			_, left, e := db.dependency(ctx, tx, p, pin)
			if e != nil {
				return e
			}
			right := left
			if pin != edges[pin] {
				_, right, e = db.dependency(ctx, tx, p, edges[pin])
				if e != nil {
					return e
				}
			}
			if pin != edges[pin] && (!left.PureHandler() || !right.PureHandler()) {
				return kernel.ErrConflict
			}
			if e = walk(left, right); e != nil {
				return e
			}
		}
		return nil
	}
	if err = walk(old, next); err != nil {
		return nil, err
	}
	return pairs, nil
}

// Serialize with reservations by other jobs for this source. The caller
// already owns its job row. A partial rollout must not strand the old cohort.
func (j upgradeJob) canDrainTraffic(ctx context.Context, tx pgx.Tx, p Principal) error {
	if e := lockOps(ctx, tx, p, "auto/"+j.source, true); e != nil {
		return e
	}
	var conflict bool
	err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM wf.upgrade_job j
 WHERE j.tenant=$1 AND j.ns=$2 AND j.source=$3 AND j.phase='planned' AND j.id<>$4
 AND EXISTS(SELECT FROM wf.upgrade_traffic t WHERE (t.tenant,t.ns,t.job)=(j.tenant,j.ns,j.id)))
 OR coalesce((SELECT percent FROM wf.upgrade_traffic WHERE tenant=$1 AND ns=$2 AND job=$4 ORDER BY revision DESC LIMIT 1),100)<>100`, p.Tenant, p.Namespace, j.source, j.id).Scan(&conflict)
	if err != nil {
		return err
	}
	if conflict {
		return kernel.ErrConflict
	}
	return nil
}

func (db Store) setTraffic(ctx context.Context, tx pgx.Tx, p Principal, j upgradeJob, cmd RecoveryCommand, out Object) error {
	if j.phase != "planned" {
		return kernel.ErrConflict
	}
	if cmd.Percent == nil || *cmd.Percent < 0 || *cmd.Percent > 100 {
		return kernel.ErrInput
	}
	if err := lockOps(ctx, tx, p, "auto/"+j.source, true); err != nil {
		return err
	}
	if err := lockOps(ctx, tx, p, "traffic/"+j.id, true); err != nil {
		return err
	}
	var current int
	var other bool
	err := tx.QueryRow(ctx, `SELECT coalesce(max(revision),0),EXISTS(
 SELECT FROM wf.upgrade_job j WHERE j.tenant=$1 AND j.ns=$2 AND j.source=$4 AND j.phase='planned' AND j.id<>$3 AND
 (EXISTS(SELECT FROM wf.upgrade_traffic t WHERE (t.tenant,t.ns,t.job)=(j.tenant,j.ns,j.id))
 OR EXISTS(SELECT FROM wf.upgrade_auto a WHERE (a.tenant,a.ns,a.job)=(j.tenant,j.ns,j.id))))
 FROM wf.upgrade_traffic WHERE tenant=$1 AND ns=$2 AND job=$3`, p.Tenant, p.Namespace, j.id, j.source).Scan(&current, &other)
	if err != nil {
		return err
	}
	if current != cmd.Revision || other {
		return kernel.ErrConflict
	}
	for _, id := range []string{j.source, j.destination} {
		if err = activeRelease(ctx, tx, p, id); err != nil {
			return err
		}
	}
	pairs, err := db.trafficPairs(ctx, tx, p, j)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO wf.upgrade_traffic(tenant,ns,job,revision,percent,actor,pairs)
 VALUES($1,$2,$3,$4,$5,$6,$7)`, p.Tenant, p.Namespace, j.id, current+1, *cmd.Percent, p.Actor, pairs)
	out["revision"], out["percent"], out["dependencies"] = current+1, *cmd.Percent, len(pairs)-1
	return err
}

func (j upgradeJob) trafficStatus(ctx context.Context, tx pgx.Tx, p Principal, out Object) error {
	var stopped bool
	var rev, pct, src, dst int
	var pairs map[string]string
	e := tx.QueryRow(ctx, `SELECT revision,percent,pairs,
 EXISTS(SELECT FROM wf.upgrade_log WHERE tenant=$1 AND ns=$2 AND job=$3 AND action='stopTraffic'),
 (SELECT count(*) FROM wf.traffic_start s WHERE (s.tenant,s.ns,s.job,s.revision)=(t.tenant,t.ns,t.job,t.revision) AND NOT destination),
 (SELECT count(*) FROM wf.traffic_start s WHERE (s.tenant,s.ns,s.job,s.revision)=(t.tenant,t.ns,t.job,t.revision) AND destination)
 FROM wf.upgrade_traffic t WHERE tenant=$1 AND ns=$2 AND job=$3 ORDER BY revision DESC LIMIT 1`, p.Tenant, p.Namespace, j.id).Scan(&rev, &pct, &pairs, &stopped, &src, &dst)
	if e == pgx.ErrNoRows {
		return nil
	}
	if e != nil {
		return e
	}
	out["traffic"] = Object{"revision": rev, "percent": pct, "dependencies": len(pairs) - 1, "sourceStarts": src, "destinationStarts": dst, "active": !stopped && j.phase != "aborted" && j.phase != "reopened"}
	return nil
}

// Bind the cohort to the scope and business key, independently of request
// order, scheduling replicas and traffic revisions. Never hash input data.
func trafficBucket(p Principal, job, business string) int {
	raw, _ := json.Marshal([]string{p.Tenant, p.Namespace, job, business})
	sum := sha256.Sum256(raw)
	return int(binary.BigEndian.Uint64(sum[:8]) % 100)
}

// StartRouted selects exactly one immutable root and its complete pinned tree.
// Use the same receipt namespace as Start to prevent replay across endpoints.
func (db Store) StartRouted(ctx context.Context, p Principal, key, job, business string, input Object) (Run, error) {
	if !db.WorkflowRecovery {
		return Run{}, ErrHidden
	}
	if p.Pool != "" {
		return Run{}, ErrDenied
	}
	if job == "" || len(job) > 128 || business == "" || len(business) > 512 || len(key) > 128 {
		return Run{}, kernel.ErrInput
	}
	return command(ctx, db, p, "start", "", key, []any{db.Pack.ID(), db.Pack.Studio().Version, "routed", job, business, input}, func(tx pgx.Tx) (Run, error) {
		if err := lockOps(ctx, tx, p, "traffic/"+job, false); err != nil {
			return Run{}, err
		}
		var stopped bool
		var revision, percent int
		var src, dst, phase string
		err := tx.QueryRow(ctx, `SELECT t.revision,t.percent,j.source,j.destination,j.phase,
 EXISTS(SELECT FROM wf.upgrade_log WHERE tenant=$1 AND ns=$2 AND job=$3 AND action='stopTraffic')
 FROM wf.upgrade_traffic t JOIN wf.upgrade_job j ON (j.tenant,j.ns,j.id)=(t.tenant,t.ns,t.job)
 WHERE t.tenant=$1 AND t.ns=$2 AND t.job=$3 ORDER BY t.revision DESC LIMIT 1`, p.Tenant, p.Namespace, job).Scan(&revision, &percent, &src, &dst, &phase, &stopped)
		if err == pgx.ErrNoRows {
			return Run{}, ErrHidden
		}
		if err != nil {
			return Run{}, err
		}
		if stopped || phase == "aborted" || phase == "reopened" || phase != "planned" && percent != 100 {
			return Run{}, kernel.ErrConflict
		}
		bucket := trafficBucket(p, job, business)
		release := src
		if bucket < percent {
			release = dst
		}
		r, err := db.startTx(ctx, tx, p, release, business, input, nil)
		if err != nil {
			return Run{}, err
		}
		_, err = tx.Exec(ctx, `INSERT INTO wf.traffic_start(tenant,ns,job,revision,run_id,bucket,destination) VALUES($1,$2,$3,$4,$5,$6,$7)`, p.Tenant, p.Namespace, job, revision, r.ID, bucket, bucket < percent)
		return r, err
	})
}

// Drain and retirement hold the exclusive release lock. Automatic approval
// also preflights this check without it, then rechecks under the drain lock.
// A route acquires its shared
// counterpart when checking both trees before a revision commits. Inspect
// the current revision only after the lock, in a fresh READ COMMITTED query.
func protectTraffic(ctx context.Context, tx pgx.Tx, p Principal, release, own string) error {
	var used bool
	err := tx.QueryRow(ctx, `SELECT EXISTS(
 SELECT FROM wf.upgrade_job j
 JOIN LATERAL (SELECT pairs FROM wf.upgrade_traffic t
 WHERE (t.tenant,t.ns,t.job)=(j.tenant,j.ns,j.id) ORDER BY revision DESC LIMIT 1) x ON true
 JOIN wf.releases r ON (r.tenant,r.ns,r.id)=(j.tenant,j.ns,$3)
 WHERE j.tenant=$1 AND j.ns=$2 AND j.id<>$4 AND j.phase IN ('planned','draining','paused','finished')
 AND NOT EXISTS(SELECT FROM wf.upgrade_log l WHERE (l.tenant,l.ns,l.job)=(j.tenant,j.ns,j.id) AND l.action='stopTraffic')
 AND ((j.phase<>'finished' AND x.pairs ? r.digest)
 OR EXISTS(SELECT FROM jsonb_each_text(x.pairs) WHERE value=r.digest)))`, p.Tenant, p.Namespace, release, own).Scan(&used)
	if err != nil {
		return err
	}
	if used {
		return kernel.ErrConflict
	}
	return nil
}

func (j upgradeJob) stopTraffic(ctx context.Context, tx pgx.Tx, p Principal) error {
	if j.phase != "finished" {
		return kernel.ErrConflict
	}
	if err := lockOps(ctx, tx, p, "traffic/"+j.id, true); err != nil {
		return err
	}
	var live bool
	err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM wf.upgrade_traffic WHERE tenant=$1 AND ns=$2 AND job=$3)
 AND NOT EXISTS(SELECT FROM wf.upgrade_log WHERE tenant=$1 AND ns=$2 AND job=$3 AND action='stopTraffic')`, p.Tenant, p.Namespace, j.id).Scan(&live)
	if err != nil {
		return err
	}
	if !live {
		return kernel.ErrConflict
	}
	return nil
}
