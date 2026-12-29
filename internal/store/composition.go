package store

import (
	"encoding/json"
	"maps"
	"strconv"
	"strings"

	"example.com/tessora/internal/compiler"
	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/registry"
)

// A typed child has a closed input contract. Preserve missing fields until
// StartExecution records their presence and applies the pinned defaults.
func invocationInput(n compiler.Node, plan *compiler.Plan, parent Object, item any) (Object, bool) {
	if !n.Control {
		return childInput(plan, parent, item)
	}
	in, ok := item.(Object)
	if !ok || in == nil {
		return nil, false
	}
	if n.InheritCase {
		in = maps.Clone(in)
		for _, key := range []string{"caseId", "revision"} {
			if _, supplied := in[key]; supplied || parent[key] == nil {
				return nil, false
			}
			in[key] = parent[key]
		}
	}
	_, valid := plan.NormalizeStart(in)
	return in, valid
}

// Check the original visit against its committed binding and history before
// advancing the window or replacing a single ordinal. The same parent run
// lock protects the generation set, and children are locked in input order.
func (w transition) verifyBatch(s kernel.State, v kernel.Visit, n compiler.Node) error {
	if !n.Control {
		return nil
	}
	d, err := registry.Digest(v.Input)
	if err != nil {
		return ErrEvidence
	}
	var valid bool
	err = w.tx.QueryRow(w.ctx, `SELECT EXISTS(SELECT FROM wf.visits v JOIN wf.history h USING(tenant,ns,run_id)
 WHERE v.tenant=$1 AND v.ns=$2 AND v.run_id=$3 AND v.id=$4 AND v.node=$5 AND v.state='WAITING'
 AND v.binding->'Input'=$6::jsonb AND h.event_type='WAIT_OPENED' AND h.payload->>'visit'=v.id
 AND h.payload->>'release'=$7 AND h.payload->>'inputDigest'=$8 AND COALESCE(h.payload->>'carried','0')=$9::text)`, w.p.Tenant, w.p.Namespace, w.run, v.ID, v.Node, v.Input, n.Uses, d, strconv.Itoa(len(s.Prefix(v.ID)))).Scan(&valid)
	if err != nil {
		return err
	}
	if !valid {
		return ErrEvidence
	}
	expected := 1
	if n.Kind == "map" {
		items, ok := v.Input["items"].([]any)
		if !ok || len(items) == 0 || len(items) > n.Limit {
			return ErrEvidence
		}
		expected = len(items)
		if expected > n.Window {
			if v.Spawned <= 0 || v.Spawned > expected || v.Spawned < expected && v.Spawned%n.Window != 0 {
				return ErrEvidence
			}
			expected = v.Spawned
		} else if v.Spawned != 0 {
			return ErrEvidence
		}
	}
	if err := w.verifyPrefix(s, v); err != nil {
		return err
	}
	rows, err := w.tx.Query(w.ctx, `SELECT c.ordinal, r.input, COALESCE(started.payload->>'inputDigest',''),
 COALESCE(rel.digest=$5 AND r.snapshot->>'Digest'=$5 AND r.snapshot->>'Status'=r.state
 AND r.input=r.snapshot->'Input'
 AND CASE WHEN r.state IN ('COMPLETED','FAILED','REJECTED','CANCELLED')
 THEN terminal.payload->>'outcome'=r.state AND terminal.payload->'output'=r.snapshot->'Summary'
 ELSE terminal.id IS NULL END,false)
 FROM wf.children c JOIN wf.runs r ON (r.tenant,r.ns,r.id)=(c.tenant,c.ns,c.child_id)
 LEFT JOIN wf.history terminal ON (terminal.tenant,terminal.ns,terminal.run_id)=(c.tenant,c.ns,c.child_id)
 AND terminal.event_type='RUN_COMPLETED'
 JOIN wf.history started ON (started.tenant,started.ns,started.run_id)=(c.tenant,c.ns,c.run_id)
 AND started.event_type='CHILD_STARTED' AND started.payload->>'visit'=c.visit_id AND started.payload->>'child'=c.child_id
 AND started.payload->>'index'=c.ordinal::text AND started.payload->>'generation'=c.generation::text AND started.payload->>'digest'=$5
 JOIN wf.releases rel ON (rel.tenant,rel.ns,rel.id)=(r.tenant,r.ns,r.release_id)
 WHERE c.tenant=$1 AND c.ns=$2 AND c.run_id=$3 AND c.visit_id=$4 AND `+latestChild+`
 ORDER BY c.ordinal FOR UPDATE OF r`, w.p.Tenant, w.p.Namespace, w.run, v.ID, strings.TrimPrefix(n.Uses, "release:"))
	if err != nil {
		return err
	}
	defer rows.Close()
	i := len(s.Prefix(v.ID))
	for rows.Next() {
		var ordinal int
		var input Object
		var recorded string
		if err = rows.Scan(&ordinal, &input, &recorded, &valid); err != nil {
			return err
		}
		actual, e := registry.Digest(input)
		if e != nil || actual != recorded || !valid || ordinal != i {
			return ErrEvidence
		}
		i++
	}
	if rows.Err() != nil {
		return rows.Err()
	}
	if i != expected {
		return ErrEvidence
	}
	return nil
}

func (w transition) finishBatch(s kernel.State, v kernel.Visit, n compiler.Node, results []Object) (kernel.State, error) {
	plan := w.reducer.Plan.(*compiler.Plan)
	values := make([]any, len(results))
	for i, value := range results {
		if !plan.ValidChildOutput(n.ID, value) {
			return w.reducer.Block(s, "INVALID_SCHEMA"), nil
		}
		values[i] = value
	}
	out := Object{"results": values}
	if n.Kind == "call" {
		out = Object{"result": values[0]}
	}
	b, e := json.Marshal(out)
	if e != nil || len(b) > 64<<10 {
		return w.reducer.Block(s, "LIMIT_EXCEEDED"), nil
	}
	d, e := registry.Digest(out)
	if e != nil {
		return w.reducer.Block(s, "MISSING_EVIDENCE"), nil
	}
	w.event(&s, "CHILDREN_COLLECTED", Object{"visit": v.ID, "count": len(values), "digest": d})
	return w.resume(s, "ok", out)
}
