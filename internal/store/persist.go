package store

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/registry"
	"example.com/tessora/internal/telemetry"
)

// The run snapshot is the reducer's restart image. Append only the delta
// to constrained relational tables in the same transaction.
func (db Store) persist(ctx context.Context, tx pgx.Tx, p Principal, run string, old, s kernel.State) error {
	return db.writeDelta(ctx, tx, p, run, old, s, nil)
}
func (db Store) writeDelta(ctx context.Context, tx pgx.Tx, p Principal, run string, old, s kernel.State, base *livePrefix) error {
	if err := db.armUndo(ctx, tx, p, run, &s); err != nil {
		return err
	}
	if len(s.Events) < len(old.Events) {
		return ErrEvidence
	}
	if base != nil {
		if !active(s) && !finalRoot(s) && s.Status != "CONTINUED" {
			r := locked{state: old, live: base}
			if err := r.expand(ctx, tx, p, run, &s); err != nil {
				return err
			}
			old, base = r.state, nil
		} else {
			for i := len(old.Events); i < len(s.Events); i++ {
				s.Events[i].Sequence = base.Count + i - len(old.Events) + 1
			}
		}
	}
	b := &pgx.Batch{}
	tenant, ns := p.Tenant, p.Namespace
	// Reconnect branch completions and long waits from durable history.
	// No collector or telemetry backend is queried inside a transaction.
	for _, event := range s.Events[len(old.Events):] {
		var kind string
		var ids []string
		switch event.Type {
		case "WAIT_CLOSED":
			kind = "workflow.resume"
			for _, prior := range old.Events {
				if prior.Type == "WAIT_OPENED" && prior.Data["visit"] == event.Data["visit"] {
					ids = append(ids, prior.ID)
				}
			}
		case "JOIN_RELEASED":
			kind = "workflow.join"
			ids = branchEvents(old, event.Data["forkVisit"])
		default:
			continue
		}
		var parents []string
		err := tx.QueryRow(ctx, `SELECT array(SELECT DISTINCT traceparent FROM wf.history
 WHERE tenant=$1 AND ns=$2 AND run_id=$3 AND traceparent<>'' AND id=ANY($4::text[]) LIMIT 64)`, tenant, ns, run, ids).Scan(&parents)
		if err != nil {
			return err
		}
		linked, span := telemetry.Linked(ctx, kind, parents)
		defer span.End()
		ctx = linked
	}
	proofs := make([]any, len(s.Events)-len(old.Events))
	if old.Digest != "" {
		if err := queueSnapshot(ctx, tx, b, p, run, old, s, base, proofs); err != nil {
			return err
		}
	}
	previous, err := chainDelta(old, s, base, proofs)
	if err != nil {
		return err
	}
	// Use a stable parent visit order before taking descendant locks.
	for _, id := range slices.Sorted(maps.Keys(s.Visits)) {
		v := s.Visits[id]
		prev, exists := old.Visits[id]
		if (!exists || prev.State == "WAITING") && (v.State == "CANCELLED" || v.State == "FAILED") {
			if err := db.transition(ctx, tx, p, run, nil).cancelChildren(id); err != nil {
				return err
			}
			b.Queue("UPDATE wf.timers SET cancelled=true WHERE tenant=$1 AND ns=$2 AND run_id=$3 AND visit_id=$4 AND fired_at IS NULL AND NOT cancelled", tenant, ns, run, id)
			b.Queue("UPDATE wf.human_task SET status='CANCELLED',revision=revision+1 WHERE tenant=$1 AND ns=$2 AND run_id=$3 AND visit_id=$4 AND status IN ('PENDING','CLAIMED')", tenant, ns, run, id)
		}
		if !exists {
			b.Queue("INSERT INTO wf.visits VALUES($1,$2,$3,$4,'root',$5,$8,$6,$7)", tenant, ns, run, id, v.Node, v.State, v, max(v.Ordinal, 1))
		} else if prev.State != v.State {
			b.Queue("UPDATE wf.visits SET state=$5 WHERE tenant=$1 AND ns=$2 AND run_id=$3 AND id=$4", tenant, ns, run, id, v.State)
		}
	}
	for _, t := range s.Tokens[len(old.Tokens):] {
		b.Queue("INSERT INTO wf.tokens VALUES($1,$2,$3,$4,NULLIF($5,''),$6,$7,$8)", tenant, ns, run, t.ID, t.Source, t.Edge, t.Target, t.Consumed)
	}
	for _, a := range s.Arrivals[len(old.Arrivals):] {
		b.Queue("INSERT INTO wf.arrivals VALUES($1,$2,$3,$4,$5)", tenant, ns, run, a.ForkVisit, a.Label)
	}
	for id, t := range s.Tasks {
		prev, exists := old.Tasks[id]
		if exists && prev.State == "QUEUED" && t.State == "CANCELLED" {
			b.Queue("UPDATE wf.attempts SET disposition='CANCELLED' WHERE tenant=$1 AND ns=$2 AND task_id=$3 AND disposition IS NULL", tenant, ns, id)
		}
		if !exists {

			if s.Service != "" {
				b.Queue("INSERT INTO wf.tasks(tenant,ns,id,run_id,visit_id,state,pool) VALUES($1,$2,$3,$4,$5,$6,'effect')", tenant, ns, id, run, t.Visit, t.State)
				continue
			}
			pool := db.Pack.Pool(t.Uses)
			if pool == "" {
				return ErrEvidence
			}
			dispatch := db.ID()
			b.Queue("INSERT INTO wf.tasks(tenant,ns,id,run_id,visit_id,state,dispatch_id,pool) VALUES($1,$2,$3,$4,$5,$6,$7,$8)", tenant, ns, id, run, t.Visit, t.State, dispatch, pool)
			if t.State == "QUEUED" {
				if err := queue(ctx, b, p, run, id, dispatch, pool, t.Uses, s.Visits[t.Visit].Input); err != nil {
					return err
				}
			}
		} else if prev.State != t.State {
			b.Queue("UPDATE wf.tasks SET state=$4 WHERE tenant=$1 AND ns=$2 AND id=$3", tenant, ns, id, t.State)
		}
	}
	traceparent := telemetry.Headers(ctx).Get("traceparent")
	if len(proofs) > 0 && previous != "" {
		// The chain continues from the event that the ledger holds last.
		// That event may be without a proof only in a run from before work
		// item 19, which is a run whose first event has none: see
		// chainRule. The statement asks for the run's last row in order.
		// Asked for by its sequence alone, a database without statistics,
		// as a new cell has for its first minute, read every event of the
		// namespace.
		b.Queue(`SELECT coalesce((SELECT sequence=$4 AND (live_prefix=$5 OR live_prefix IS NULL AND
 (SELECT f.live_prefix IS NULL FROM wf.history f WHERE f.tenant=$1 AND f.ns=$2 AND f.run_id=$3 ORDER BY f.sequence LIMIT 1))
 FROM wf.history WHERE tenant=$1 AND ns=$2 AND run_id=$3 ORDER BY sequence DESC LIMIT 1),false)`, tenant, ns, run, s.Events[len(old.Events)].Sequence-1, previous).QueryRow(func(row pgx.Row) error {
			var linked bool
			if err := row.Scan(&linked); err != nil {
				return err
			}
			if !linked {
				return ErrEvidence
			}
			return nil
		})
	}
	for i, e := range s.Events[len(old.Events):] {
		b.Queue("INSERT INTO wf.history(tenant,ns,run_id,sequence,id,event_type,actor,payload,traceparent,live_prefix) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)", tenant, ns, run, e.Sequence, e.ID, e.Type, p.Actor, e.Data, traceparent, proofs[i])
	}
	return tx.SendBatch(ctx, b).Close()
}

func queue(ctx context.Context, b *pgx.Batch, p Principal, run, id, dispatch, pool, uses string, input Object) error {
	envelope := Object{"id": dispatch, "version": 1, "kind": "dispatch", "tenant": p.Tenant, "namespace": p.Namespace, "taskId": id, "executionId": run, "dispatchId": dispatch, "pool": pool, "capability": uses, "input": input}
	raw, err := json.Marshal(envelope)
	if err != nil || len(raw) > 64<<10 {
		return ErrLimit
	}
	h := telemetry.Headers(ctx)
	b.Queue("INSERT INTO wf.outbox(tenant,ns,id,subject,envelope,traceparent,tracestate) VALUES($1,$2,$3,$4,$5,$6,$7)", p.Tenant, p.Namespace, dispatch, "cmd.v1."+p.Tenant+"."+pool+".pure", raw, h.Get("traceparent"), h.Get("tracestate"))
	return nil
}

type locked struct {
	continuedNext string
	cutVerified   bool
	live          *livePrefix
	state         kernel.State
	release       string
	revision      int
	now           time.Time
}

func lockRun(ctx context.Context, tx pgx.Tx, p Principal, id string) (locked, error) {
	return lockState(ctx, tx, p, id, fullHistory)
}
func lockState(ctx context.Context, tx pgx.Tx, p Principal, id string, mode historyMode) (locked, error) {
	var r locked
	var image liveImage
	var packed, live, valid bool
	err := tx.QueryRow(ctx, `SELECT CASE WHEN state='CONTINUED' THEN snapshot-'Events' ELSE snapshot END,release_id,revision,state='CONTINUED' OR snapshot ? 'HistoryRef',snapshot ? 'Live',
 CASE WHEN snapshot ? 'Closed' THEN jsonb_typeof(snapshot->'Closed')='object' WHEN snapshot ? 'Live' THEN live_epoch IS NOT NULL AND snapshot->>'Status'=state
 AND snapshot->'Events'='null'::jsonb AND snapshot->'Input'=input
 ELSE live_epoch IS NULL END IS TRUE FROM wf.runs r WHERE tenant=$1 AND ns=$2 AND id=$3 FOR UPDATE`, p.Tenant, p.Namespace, id).Scan(&image, &r.release, &r.revision, &packed, &live, &valid)
	r.state = image.State
	if err == nil && (!valid || live && (packed || image.Live == nil || image.Live.Count < liveThreshold || len(image.Live.Proof) != 64 || !active(r.state))) {
		return locked{}, ErrEvidence
	}
	if err == nil && image.Closed != nil {
		// FOR UPDATE can wait for a closer and return its new row while a
		// subquery still sees the pre-close ledger. Verify after the wait.
		if e := tx.QueryRow(ctx, `SELECT (`+validClosed+`) IS TRUE FROM wf.runs r WHERE tenant=$1 AND ns=$2 AND id=$3`, p.Tenant, p.Namespace, id).Scan(&valid); e != nil {
			return locked{}, e
		}
		if !valid || !finalRoot(r.state) {
			return locked{}, ErrEvidence
		}
	}
	if err == nil && live {
		// Use a new statement snapshot after any wait for the run lock.
		var count int
		var proof string
		if e := tx.QueryRow(ctx, `SELECT sequence,coalesce(live_prefix,'') FROM wf.history WHERE tenant=$1 AND ns=$2 AND run_id=$3 ORDER BY sequence DESC LIMIT 1`, p.Tenant, p.Namespace, id).Scan(&count, &proof); e != nil {
			if e == pgx.ErrNoRows {
				return locked{}, ErrEvidence
			}
			return locked{}, e
		}
		if count != image.Live.Count || proof != image.Live.Proof {
			return locked{}, ErrEvidence
		}
		r.live = image.Live
		switch {
		case mode == singleEvent && r.state.Pending == "":
		case mode == cutHistory || mode == execution && r.state.Segment != nil && r.state.Segment.Barrier != nil:
			err = r.prepareCut(ctx, tx, p, id, nil)
		case mode == execution:
			r.state.Events, err = projectEvents(ctx, tx, p, id)
			if err == nil && len(r.state.Events) > 4096 {
				err = r.expand(ctx, tx, p, id, nil)
			}
		default:
			err = r.expand(ctx, tx, p, id, nil)
		}
	}
	if err == nil && packed {
		frame, e := readFrame(ctx, tx, p, id, false)
		if e != nil {
			return locked{}, e
		}
		r.state = frame.state
		r.continuedNext, _ = frame.last.Data["next"].(string)
	}
	if err == nil && r.state.Control != nil {
		digest, e := registry.Digest(r.state.Control)
		if e != nil {
			return locked{}, ErrEvidence
		}
		var expected string
		err = tx.QueryRow(ctx, `SELECT COALESCE((SELECT CASE event_type WHEN 'CONTROL_STEP' THEN payload->>'digest' ELSE payload->>'control' END
   FROM wf.history WHERE tenant=$1 AND ns=$2 AND run_id=$3 AND event_type IN ('CONTROL_STEP','SEGMENT_STARTED')
   ORDER BY sequence DESC LIMIT 1),'')`, p.Tenant, p.Namespace, id).Scan(&expected)
		if err == nil && expected != digest {
			return locked{}, ErrEvidence
		}
	}
	if err == nil {
		err = tx.QueryRow(ctx, "SELECT clock_timestamp()").Scan(&r.now)
	}
	return r, err
}
func (db Store) event(s *kernel.State, kind string, data Object) {
	s.Events = append(s.Events, kernel.Event{ID: db.ID(), Sequence: len(s.Events) + 1, Type: kind, Data: data})
}

// Select only the last completed task per contributing branch. The current
// completion is linked by its active span. A branch can contain nested forks.
func branchEvents(s kernel.State, fork any) []string {
	seen := map[string]bool{}
	var ids []string
	for i := len(s.Events) - 1; i >= 0; i-- {
		event := s.Events[i]
		if event.Type != "TASK_SUCCEEDED" {
			continue
		}
		id, _ := event.Data["taskId"].(string)
		scope := s.Visits[s.Tasks[id].Visit].Scope
		for depth := 0; scope.ForkVisit != "" && depth < len(s.Visits); depth++ {
			if scope.ForkVisit == fork {
				if !seen[scope.Label] {
					ids = append(ids, event.ID)
					seen[scope.Label] = true
				}
				break
			}
			scope = s.Visits[scope.ForkVisit].Scope
		}
	}
	return ids
}
