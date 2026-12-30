package store

import (
	"reflect"

	"example.com/tessora/internal/kernel"
)

func forwardVisit(s kernel.State, u kernel.Undo) kernel.Visit {
	if u.Origin == "" {
		return s.Visits[u.Visit]
	}
	return kernel.Visit{ID: u.Visit, Node: u.Node, Ordinal: u.Ordinal, State: "SUCCEEDED"}
}

// Follow carried receipts directly to their original registration, never a
// snapshot alone. Check the entire outstanding stack in completion order.
func (w transition) checkedStack(s kernel.State) ([]kernel.Undo, error) {
	rows, err := w.tx.Query(w.ctx, `WITH pending AS (
 SELECT h.sequence,h.payload->>'visit' AS visit,h.payload->>'handler' AS handler,
 CASE WHEN h.event_type='COMPENSATION_CARRIED' THEN h.payload->>'origin' ELSE $3 END AS origin
 FROM wf.history h WHERE h.tenant=$1 AND h.ns=$2 AND h.run_id=$3
 AND h.event_type IN ('COMPENSATION_REGISTERED','COMPENSATION_CARRIED')
 AND NOT EXISTS(SELECT FROM wf.history fin WHERE fin.tenant=$1 AND fin.ns=$2 AND fin.run_id=$3
 AND ((fin.event_type='COMPENSATION_COMPLETED' AND fin.payload->>'forward'=h.payload->>'visit')
 OR (fin.event_type='COMPENSATION_WAIVED' AND fin.payload->>'target'=h.payload->>'visit'))))
 SELECT p.origin,p.visit,p.handler,v.node,(v.binding->>'Ordinal')::int,done.payload->'output'
 FROM pending p
 LEFT JOIN wf.visits v ON (v.tenant,v.ns,v.run_id,v.id)=($1,$2,p.origin,p.visit) AND (v.state='SUCCEEDED' OR (v.state='CONTINUED' AND p.origin<>$3 AND EXISTS(
 SELECT FROM wf.history cut WHERE (cut.tenant,cut.ns,cut.run_id)=(v.tenant,v.ns,v.run_id)
 AND cut.event_type='SEGMENT_CLOSED' AND cut.payload->>'visit'=p.visit)))
 LEFT JOIN wf.children c ON (c.tenant,c.ns,c.run_id,c.visit_id)=(v.tenant,v.ns,v.run_id,v.id) AND c.ordinal=0 AND c.generation=0
 LEFT JOIN wf.history reg ON (reg.tenant,reg.ns,reg.run_id)=(c.tenant,c.ns,c.run_id)
 AND reg.event_type='COMPENSATION_REGISTERED' AND reg.payload->>'visit'=p.visit
 AND reg.payload->>'child'=c.child_id AND reg.payload->>'handler'=p.handler
 LEFT JOIN wf.history done ON (done.tenant,done.ns,done.run_id)=(reg.tenant,reg.ns,c.child_id)
 AND done.event_type='RUN_COMPLETED' AND done.payload->>'outcome'='COMPLETED'
 ORDER BY p.sequence`, w.p.Tenant, w.p.Namespace, w.run)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []kernel.Undo
	for rows.Next() {
		var u kernel.Undo
		if len(result) >= len(s.Undo) || rows.Scan(&u.Origin, &u.Visit, &u.Handler, &u.Node, &u.Ordinal, &u.Input) != nil || u.Input == nil {
			return nil, ErrEvidence
		}
		old := s.Undo[len(result)]
		v := forwardVisit(s, old)
		if v.ID != u.Visit || v.State != "SUCCEEDED" || v.Node != u.Node || v.Ordinal != u.Ordinal || old.Visit != u.Visit || old.Handler != u.Handler ||
			(old.Origin == "" && u.Origin != w.run) || (old.Origin != "" && old.Origin != u.Origin) || !reflect.DeepEqual(old.Input, u.Input) {
			return nil, ErrEvidence
		}
		n := w.reducer.Plan.Step(u.Node)
		if !n.Control || n.Kind != "call" || n.Compensate != u.Handler {
			return nil, ErrEvidence
		}
		result = append(result, u)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if len(result) != len(s.Undo) {
		return nil, ErrEvidence
	}
	return result, nil
}
