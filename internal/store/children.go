package store

import (
	"context"
	"encoding/json"
	"maps"
	"strings"

	"github.com/jackc/pgx/v5"

	"example.com/tessora/internal/compiler"
	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/registry"
)

// Only the legacy lab aliases project an item to text.
func (w transition) childText(kind string, item any) string {
	if obj, ok := item.(Object); ok && kind == "map" {
		return w.Pack.MapText(obj)
	}
	text, _ := item.(string)
	return text
}

func (w transition) spawn(s kernel.State, n compiler.Node, v kernel.Visit) (kernel.State, error) {
	if n.InheritCase {
		// A later window must use the immutable admitted input, even if
		// the mutable snapshot was damaged between batches.
		var bound bool
		if err := w.tx.QueryRow(w.ctx, `SELECT EXISTS(SELECT FROM wf.runs r
 JOIN wf.case_record c ON c.tenant=r.tenant AND c.ns=r.ns AND c.id=r.input->>'caseId'
 WHERE r.tenant=$1 AND r.ns=$2 AND r.id=$3 AND r.input=$4::jsonb
 AND c.status='ACTIVE' AND to_jsonb(c.revision)=r.input->'revision' FOR SHARE OF c)`,
			w.p.Tenant, w.p.Namespace, w.run, s.Input).Scan(&bound); err != nil {
			return s, err
		}
		if !bound {
			return w.reducer.Block(s, "MISSING_EVIDENCE"), nil
		}
	}
	items := []any{v.Input["text"]}
	if n.Kind == "map" {
		var ok bool
		items, ok = v.Input["items"].([]any)
		if !ok || len(items) > n.Limit {
			return w.reducer.Block(s, "MAP_LIMIT"), nil
		}
		if len(items) == 0 {
			if n.Control {
				return w.finishBatch(s, v, n, nil)
			}
			return w.resume(s, "ok", Object{"results": []any{}})
		}
	}
	t, ns := w.p.Tenant, w.p.Namespace
	inputs := make([]Object, len(items))
	var plan *compiler.Plan
	var release string
	var err error
	if digest, ok := strings.CutPrefix(n.Uses, "release:"); ok {
		release, plan, err = w.dependency(w.ctx, w.tx, w.p, digest)
		if err != nil {
			return s, err
		}
		if n.Kind == "call" {
			items[0] = v.Input["input"]
		}
		for i, item := range items {
			input, valid := invocationInput(n, plan, s.Input, item)
			if !valid {
				return w.reducer.Block(s, "INVALID_SCHEMA"), nil
			}
			inputs[i] = input
		}
	} else {
		for i, item := range items {
			text := w.childText(n.Kind, item)
			if text == "" || len(text) > 2048 {
				return w.reducer.Block(s, "INVALID_SCHEMA"), nil
			}
			inputs[i] = Object{"text": text}
		}
		plan, err = compiler.Child(ns, n.Uses)
		if err != nil {
			return s, err
		}
		_, err = w.tx.Exec(w.ctx, "INSERT INTO wf.releases VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT DO NOTHING", t, ns, w.ID(), plan.Digest(), plan.Graph(), plan.Lock())
		if err != nil {
			return s, err
		}
		err = w.tx.QueryRow(w.ctx, "SELECT id FROM wf.releases WHERE tenant=$1 AND ns=$2 AND digest=$3", t, ns, plan.Digest()).Scan(&release)
		if err != nil {
			return s, err
		}
	}
	if plan.Digest() != w.reducer.Plan.Lock()[n.Uses] {
		return s, kernel.ErrConflict
	}
	if v.Spawned == 0 {
		if err = w.timer(v, "children", n.Timeout(), ""); err != nil {
			return s, err
		}
	}
	return w.launch(s, n, v, plan, release, inputs)
}

func (w transition) launch(s kernel.State, n compiler.Node, v kernel.Visit, plan *compiler.Plan, release string, inputs []Object) (kernel.State, error) {
	return w.launchGeneration(s, n, v, plan, release, inputs, v.Spawned, 0, "")
}

func (w transition) launchGeneration(s kernel.State, n compiler.Node, v kernel.Visit, plan *compiler.Plan, release string, inputs []Object, start, generation int, execution string) (kernel.State, error) {
	t, ns := w.p.Tenant, w.p.Namespace
	if generation == 0 && n.Kind == "map" && len(inputs) > n.Window {
		end := min(start+n.Window, len(inputs))
		inputs = inputs[start:end]
		v.Spawned = end
		s.Visits = maps.Clone(s.Visits)
		s.Visits[v.ID] = v
		w.event(&s, "MAP_WINDOW_OPENED", Object{"visit": v.ID, "offset": start, "count": len(inputs)})
	}
	// A locked parent may still call its retired dependency. Its
	// digest was pinned when the parent was admitted.
	child := w.reducer
	child.Plan = plan
	for i, input := range inputs {
		id := w.ID()
		stable := execution
		if stable == "" {
			stable = id
		}
		state, err := child.StartExecution(input, stable)
		if err != nil {
			return s, err
		}
		_, err = w.tx.Exec(w.ctx, "INSERT INTO wf.runs(tenant,ns,id,release_id,business_key,input,state,snapshot) VALUES($1,$2,$3,$4,$5,$6,$7,$8)", t, ns, id, release, id, state.Input, state.Status, state)
		if err != nil {
			return s, err
		}
		_, err = w.tx.Exec(w.ctx, "INSERT INTO wf.children(tenant,ns,run_id,visit_id,ordinal,child_id,generation) VALUES($1,$2,$3,$4,$5,$6,$7)", t, ns, w.run, v.ID, start+i, id, generation)
		if err != nil {
			return s, err
		}
		if len(state.Opened) > 0 {
			cw := w.transition(w.ctx, w.tx, w.p, id, plan)
			cw.reducer.Now = w.reducer.Now
			state, err = cw.enter(state)
			if err != nil {
				return s, err
			}
			_, err = w.tx.Exec(w.ctx, "UPDATE wf.runs SET state=$4,snapshot=$5 WHERE tenant=$1 AND ns=$2 AND id=$3", t, ns, id, state.Status, state)
			if err != nil {
				return s, err
			}
		}
		if err = w.persist(w.ctx, w.tx, w.p, id, kernel.State{}, state); err != nil {
			return s, err
		}
		event := Object{"visit": v.ID, "index": start + i, "child": id}
		if n.Control {
			d, e := registry.Digest(state.Input)
			if e != nil {
				return s, ErrEvidence
			}
			event["inputDigest"] = d
			event["generation"] = generation
			event["digest"] = plan.Digest()
		}
		w.event(&s, "CHILD_STARTED", event)
	}
	return s, nil
}

func (w transition) children(s kernel.State, timeout bool) (kernel.State, error) {
	v := s.Visits[s.Pending]
	n := compiler.Node(w.reducer.Plan.Step(v.Node))
	count, offset := 1, 0
	if n.Kind == "map" {
		items, ok := v.Input["items"].([]any)
		if !ok || len(items) == 0 || len(items) > n.Limit || v.Spawned < 0 || v.Spawned > len(items) {
			return w.reducer.Block(s, "MAP_LIMIT"), nil
		}
		count = len(items)
		// Intermediate checkpoints need only the last batch. Revalidate the
		// full ordinal sequence and collect all summaries at the final barrier.
		if v.Spawned > 0 && v.Spawned < count {
			if n.Window <= 0 || v.Spawned%n.Window != 0 {
				return w.reducer.Block(s, "MISSING_CHILD"), nil
			}
			offset = v.Spawned - n.Window
		}
	}
	prefix := s.Prefix(v.ID)
	offset = max(offset, len(prefix))
	rows, err := w.tx.Query(w.ctx, `SELECT c.ordinal,r.id,r.state,r.snapshot->'Summary' FROM wf.children c JOIN wf.runs r
 ON (r.tenant,r.ns,r.id)=(c.tenant,c.ns,c.child_id) WHERE c.tenant=$1 AND c.ns=$2 AND c.run_id=$3 AND c.visit_id=$4 AND c.ordinal >= $5 AND `+latestChild+` ORDER BY c.ordinal FOR UPDATE OF r`, w.p.Tenant, w.p.Namespace, w.run, s.Pending, offset)
	if err != nil {
		return s, err
	}
	type result struct {
		Index     int
		ID, State string
		Output    json.RawMessage
	}
	// Bound retained summaries while scanning. Still check every ordinal
	// and prioritize failures over a partial oversized aggregate.
	total := 0
	children, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (result, error) {
		c, e := pgx.RowToStructByPos[result](row)
		if e != nil || !n.Control {
			return c, e
		}
		if c.State != "COMPLETED" || (v.Spawned > 0 && v.Spawned < count) || total > 64<<10 {
			c.Output = nil
			return c, nil
		}
		var value Object
		if err := json.Unmarshal(c.Output, &value); err != nil {
			return c, err
		}
		c.Output, e = json.Marshal(value)
		total += len(c.Output)
		if total > 64<<10 {
			c.Output = nil
		}
		return c, e
	})
	if err != nil {
		return s, err
	}
	expected := count
	if v.Spawned > 0 {
		expected = v.Spawned
	}
	if len(children) != expected-offset || expected > count {
		return w.reducer.Block(s, "MISSING_CHILD"), nil
	}
	results := make([]Object, count)
	copy(results, prefix)
	failed := false
	known := true
	for i, c := range children {
		if c.Index != offset+i {
			return w.reducer.Block(s, "MISSING_CHILD"), nil
		}
		if c.State != "COMPLETED" {
			if liveChild(c.State) && !timeout {
				return s, kernel.ErrConflict
			}
			failed = true
			if c.State != "REJECTED" && c.State != "FAILED" {
				known = false
			}
			w.event(&s, "CHILD_FAILED", Object{"visit": v.ID, "index": c.Index, "status": c.State})
			continue
		}
		if expected < count || total > 64<<10 {
			continue
		}
		if err = json.Unmarshal(c.Output, &results[c.Index]); err != nil {
			return s, err
		}
	}
	if failed {
		if err = w.cancelChildren(v.ID); err != nil {
			return s, err
		}
		if s.Status == "COMPENSATING" {
			return w.reducer.Block(s, "COMPENSATION_FAILED"), nil
		}
		if known && len(s.Undo) > 0 {
			return w.reducer.Block(s, "CHILD_REJECTED"), nil
		}
		return w.reducer.Block(s, "CHILD_FAILED"), nil
	}
	if total > 64<<10 {
		return w.reducer.Block(s, "LIMIT_EXCEEDED"), nil
	}
	if expected < count {
		if timeout {
			return w.reducer.Block(s, "MAP_DEADLINE"), nil
		}
		return w.spawn(s, n, v)
	}
	if s.Status == "COMPENSATING" {
		return w.undoComplete(s, children[0].ID)
	}
	if n.Kind == "call" && n.Compensate != "" && len(prefix) > 0 {
		// The predecessor registered the successful call during the cut.
		stack, e := w.checkedStack(s)
		if e != nil && e != ErrEvidence {
			return s, e
		}
		if e != nil || len(stack) == 0 || stack[len(stack)-1].Origin != s.Segment.Previous || stack[len(stack)-1].Node != v.Node || stack[len(stack)-1].Ordinal != v.Ordinal {
			return w.reducer.Block(s, "COMPENSATION_INVALID"), nil
		}
	} else if n.Kind == "call" && n.Compensate != "" {
		if n.Control && !w.reducer.Plan.(*compiler.Plan).ValidChildOutput(n.ID, results[0]) {
			return w.reducer.Block(s, "INVALID_SCHEMA"), nil
		}
		s.Undo = append(s.Undo, kernel.Undo{Visit: v.ID, Handler: n.Compensate, Input: results[0]})
		w.event(&s, "COMPENSATION_REGISTERED", Object{"visit": v.ID, "child": children[0].ID, "handler": n.Compensate})
	}
	if n.Control {
		return w.finishBatch(s, v, n, results)
	}
	if n.Kind == "call" {
		if strings.HasPrefix(n.Uses, "release:") {
			return w.resume(s, "ok", Object{"result": results[0]})
		}
		return w.resume(s, "ok", results[0])
	}
	return w.resume(s, "ok", Object{"results": results})
}

func (w transition) cancelChildren(visit string) error {
	rows, err := w.tx.Query(w.ctx, "SELECT child_id FROM wf.children WHERE tenant=$1 AND ns=$2 AND run_id=$3 AND visit_id=$4 ORDER BY ordinal,generation", w.p.Tenant, w.p.Namespace, w.run, visit)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, id := range ids {
		r, err := lockRun(w.ctx, w.tx, w.p, id)
		if err != nil {
			return err
		}
		if !liveChild(r.state.Status) {
			continue
		}
		_, err = w.tx.Exec(w.ctx, `UPDATE wf.attempts a SET disposition='CANCELLED' FROM wf.tasks t
 WHERE (a.tenant,a.ns,a.task_id)=(t.tenant,t.ns,t.id) AND t.tenant=$1 AND t.ns=$2 AND t.run_id=$3 AND a.disposition IS NULL`, w.p.Tenant, w.p.Namespace, id)
		if err != nil {
			return err
		}
		next := kernel.Cancel(r.state)
		w.event(&next, "RUN_CANCELLED", Object{"parent": w.run})
		if err = w.persist(w.ctx, w.tx, w.p, id, r.state, next); err != nil {
			return err
		}
	}
	return nil
}

// A delayed scheduler sweep cannot extend a child's execution window.
// Call only while holding the child run lock, which also fences cancellation.
func (db Store) checkWindow(ctx context.Context, tx pgx.Tx, p Principal, run string) error {
	var closed bool
	err := tx.QueryRow(ctx, "SELECT "+closedWindow("$3", "$4"), p.Tenant, p.Namespace, run, db.now()).Scan(&closed)
	if err != nil {
		return err
	}
	if closed {
		return ErrStale
	}
	return nil
}
