package store

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"example.com/tessora/internal/compiler"
	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/registry"
	"github.com/jackc/pgx/v5"
)

// A segment never takes ownership of a live child. Only a contiguous,
// successful prefix moves forward. The predecessor keeps the original rows.
func (w transition) captureBarrier(s kernel.State, n compiler.Node, successor string) (*kernel.Barrier, error) {
	v := s.Visits[s.Pending]
	if err := w.verifyBatch(s, v, n); err != nil {
		return nil, err
	}
	var due time.Time
	err := w.tx.QueryRow(w.ctx, `SELECT due_at FROM wf.timers WHERE tenant=$1 AND ns=$2 AND run_id=$3 AND visit_id=$4
 AND kind='children' AND generation=$5 AND NOT restart_pending AND NOT cancelled AND fired_at IS NULL FOR UPDATE`, w.p.Tenant, w.p.Namespace, w.run, v.ID, v.Ordinal).Scan(&due)
	if err == pgx.ErrNoRows {
		return nil, kernel.ErrConflict
	}
	if err != nil {
		return nil, err
	}
	if !w.now().Before(due) {
		return nil, kernel.ErrConflict
	}

	prefix := s.Prefix(v.ID)
	rows, err := w.tx.Query(w.ctx, `SELECT r.state,r.snapshot->'Summary' FROM wf.children c
 JOIN wf.runs r ON (r.tenant,r.ns,r.id)=(c.tenant,c.ns,c.child_id)
 WHERE c.tenant=$1 AND c.ns=$2 AND c.run_id=$3 AND c.visit_id=$4 AND `+latestChild+` ORDER BY c.ordinal`, w.p.Tenant, w.p.Namespace, w.run, v.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	results := slices.Clone(prefix)
	encoded, err := json.Marshal(prefix)
	if err != nil {
		return nil, ErrEvidence
	}
	size := len(encoded)
	for rows.Next() {
		var state string
		var result Object
		if err = rows.Scan(&state, &result); err != nil {
			return nil, err
		}
		if state != "COMPLETED" {
			return nil, kernel.ErrConflict
		}
		if !w.reducer.Plan.(*compiler.Plan).ValidChildOutput(n.ID, result) {
			return nil, kernel.ErrConflict
		}
		data, e := json.Marshal(result)
		size += len(data)
		// Fall back to the normal barrier, which reports aggregate overflow.
		if e != nil || size > 64<<10 {
			return nil, kernel.ErrConflict
		}
		results = append(results, result)
	}
	if rows.Err() != nil {
		return nil, rows.Err()
	}
	if len(results) == len(prefix) {
		return nil, kernel.ErrConflict
	}
	// Check descendant work independently of the materialized run summary.
	var busy bool
	err = w.tx.QueryRow(w.ctx, `WITH RECURSIVE tree(id) AS (
 SELECT child_id FROM wf.children WHERE tenant=$1 AND ns=$2 AND run_id=$3
 UNION SELECT c.child_id FROM tree x JOIN wf.children c ON c.run_id=x.id WHERE c.tenant=$1 AND c.ns=$2)
 SELECT EXISTS(SELECT FROM tree x
 JOIN wf.runs r ON r.id=x.id AND r.tenant=$1 AND r.ns=$2
 WHERE r.state IN ('RUNNING','WAITING','PAUSED','PAUSING','COMPENSATING')
 OR EXISTS(SELECT FROM wf.timers WHERE tenant=$1 AND ns=$2 AND run_id=x.id AND fired_at IS NULL AND NOT cancelled)
 OR EXISTS(SELECT FROM wf.human_task WHERE tenant=$1 AND ns=$2 AND run_id=x.id AND status IN ('PENDING','CLAIMED'))
 OR EXISTS(SELECT FROM wf.effect_series WHERE tenant=$1 AND ns=$2 AND run_id=x.id)
 OR EXISTS(SELECT FROM wf.tasks t WHERE t.tenant=$1 AND t.ns=$2 AND t.run_id=x.id AND
 (t.state IN ('QUEUED','RUNNING') OR EXISTS(SELECT FROM wf.attempts a WHERE a.tenant=$1 AND a.ns=$2 AND a.task_id=t.id AND a.disposition IS NULL)
 OR EXISTS(SELECT FROM wf.effects e WHERE e.tenant=$1 AND e.ns=$2 AND e.task_id=t.id))))`, w.p.Tenant, w.p.Namespace, w.run).Scan(&busy)
	if err != nil {
		return nil, err
	}
	if busy {
		return nil, ErrEvidence
	}
	return &kernel.Barrier{Visit: successor, DueMicros: due.UnixMicro(), Results: results}, nil
}

// Transfer a single timer without opening another window. The next Tick
// resumes the checkpoint even after an intervening scheduler process loss.
func (db Store) moveBarrier(ctx context.Context, tx pgx.Tx, p Principal, c cut, id string, v kernel.Visit, next *kernel.State) error {
	b := next.Segment.Barrier
	due := time.UnixMicro(b.DueMicros)
	if !db.now().Before(due) {
		return kernel.ErrConflict
	}
	tag, err := tx.Exec(ctx, `UPDATE wf.timers SET cancelled=true WHERE tenant=$1 AND ns=$2 AND run_id=$3 AND visit_id=$4
 AND kind='children' AND due_at=$5 AND NOT restart_pending AND NOT cancelled AND fired_at IS NULL`, p.Tenant, p.Namespace, c.run, c.visit, due)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrEvidence
	}
	_, err = tx.Exec(ctx, `INSERT INTO wf.timers(tenant,ns,id,run_id,visit_id,kind,generation,due_at)
 VALUES($1,$2,$3,$4,$5,'children',$6,$7)`, p.Tenant, p.Namespace, db.ID(), id, next.Pending, v.Ordinal, due)
	if err != nil {
		return err
	}
	digest, err := registry.Digest(v.Input)
	if err != nil {
		return ErrEvidence
	}
	n := c.plan.Step(v.Node)
	db.event(next, "WAIT_OPENED", Object{"visit": next.Pending, "node": v.Node, "kind": n.Kind, "inputDigest": digest, "release": n.Uses, "carried": len(b.Results)})
	return nil
}

func (w transition) verifyPrefix(s kernel.State, v kernel.Visit) error {
	if s.Segment == nil || s.Segment.Barrier == nil || s.Segment.Barrier.Visit != v.ID {
		return nil
	}
	b := s.Segment.Barrier
	if len(b.Results) == 0 || len(s.Events) == 0 {
		return ErrEvidence
	}
	budget, err := registry.Digest(s.Segment)
	if err != nil {
		return ErrEvidence
	}
	var ok bool
	err = w.tx.QueryRow(w.ctx, `SELECT EXISTS(SELECT FROM wf.history h
 JOIN wf.timers t ON (t.tenant,t.ns,t.run_id)=(h.tenant,h.ns,$4)
 JOIN wf.runs r ON (r.tenant,r.ns,r.id)=(h.tenant,h.ns,h.run_id)
 JOIN wf.runs successor ON (successor.tenant,successor.ns,successor.id)=(h.tenant,h.ns,$4)
 JOIN wf.history first ON (first.tenant,first.ns,first.run_id,first.sequence)=(h.tenant,h.ns,$4,1)
 WHERE h.tenant=$1 AND h.ns=$2 AND h.run_id=$3 AND h.event_type='SEGMENT_CLOSED'
 AND h.payload->>'next'=$4 AND h.payload->>'budget'=$5 AND h.payload->>'release'=$6
 AND t.run_id=$4 AND t.visit_id=$7 AND t.kind='children' AND t.generation=$8
 AND t.due_at=$9 AND NOT t.cancelled AND t.fired_at IS NULL
 AND successor.input=$10::jsonb AND r.input=successor.input AND (r.release_id=successor.release_id OR
 (h.payload->>'action'='migrate' AND first.payload->>'action'='migrate' AND first.payload->>'release'=$6
 AND EXISTS(SELECT FROM wf.releases rel WHERE (rel.tenant,rel.ns,rel.id,rel.digest)=($1,$2,successor.release_id,$6))))
 AND first.id=$11 AND first.event_type='SEGMENT_STARTED' AND first.payload=$12::jsonb)`, w.p.Tenant, w.p.Namespace, s.Segment.Previous, w.run, budget, s.Digest, v.ID, v.Ordinal, time.UnixMicro(b.DueMicros), s.Input, s.Events[0].ID, s.Events[0].Data).Scan(&ok)
	if err != nil {
		return err
	}
	if !ok {
		return ErrEvidence
	}
	return verifyCarry(w.ctx, w.tx, w.p, w.run, s, w.reducer.Plan.(*compiler.Plan))
}

// A failed automatic cut rolls back only its own changes. Ordinary ineligible
// barriers (including pending operator retries) keep their normal semantics.
func (w transition) autoBarrier(r locked) (bool, error) {
	var owner string
	err := w.tx.QueryRow(w.ctx, "SELECT "+initiatorSQL+" FROM wf.history h WHERE tenant=$1 AND ns=$2 AND run_id=$3 AND sequence=1", w.p.Tenant, w.p.Namespace, w.run).Scan(&owner)
	if err != nil {
		return false, err
	}
	sp, err := w.tx.Begin(w.ctx)
	if err != nil {
		return false, err
	}
	defer sp.Rollback(w.ctx)
	_, err = w.checkpointRun(w.ctx, sp, w.p, w.run, owner, r, RecoveryCommand{Action: "automatic", Target: r.state.Pending})
	if err == nil {
		return true, sp.Commit(w.ctx)
	}
	if e := sp.Rollback(w.ctx); e != nil {
		return false, e
	}
	switch err {
	case kernel.ErrConflict, ErrDenied, ErrHidden:
		return false, nil
	case ErrEvidence:
		blocked := w.reducer.Block(r.state, "MISSING_EVIDENCE")
		return true, w.persistTransition(w.ctx, w.tx, w.p, w.run, r, blocked)
	default:
		return false, err
	}
}
