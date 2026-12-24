package store

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5"

	"example.com/tessora/internal/compiler"
	"example.com/tessora/internal/kernel"
)

// The child receives only text, never parent bindings or sibling outputs.
func (w transition) childText(kind string, item any) string {
	if obj, ok := item.(Object); ok && kind == "map" {
		return w.Pack.MapText(obj)
	}
	text, _ := item.(string)
	return text
}

func (w transition) spawn(s kernel.State, n compiler.Node, v kernel.Visit) (kernel.State, error) {
	items := []any{v.Input["text"]}
	if n.Kind == "map" {
		var ok bool
		items, ok = v.Input["items"].([]any)
		if !ok || len(items) > 16 {
			return w.reducer.Block(s, "MAP_LIMIT"), nil
		}
		if len(items) == 0 {
			return w.resume(s, "ok", Object{"results": []any{}})
		}
	}
	texts := make([]string, len(items))
	for i, item := range items {
		texts[i] = w.childText(n.Kind, item)
		if texts[i] == "" || len(texts[i]) > 2048 {
			return w.reducer.Block(s, "INVALID_SCHEMA"), nil
		}
	}
	plan, err := compiler.Child(w.p.Namespace, n.Uses)
	if err != nil {
		return s, err
	}
	if plan.Digest() != w.reducer.Plan.Lock()[n.Uses] {
		return s, kernel.ErrConflict
	}
	t, ns := w.p.Tenant, w.p.Namespace
	_, err = w.tx.Exec(w.ctx, "INSERT INTO wf.releases VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT DO NOTHING", t, ns, w.ID(), plan.Digest(), plan.Graph(), plan.Lock())
	if err != nil {
		return s, err
	}
	var release string
	err = w.tx.QueryRow(w.ctx, "SELECT id FROM wf.releases WHERE tenant=$1 AND ns=$2 AND digest=$3", t, ns, plan.Digest()).Scan(&release)
	if err != nil {
		return s, err
	}
	// A locked parent may still call its retired dependency. Its
	// digest was pinned when the parent was admitted.
	child := w.reducer
	child.Plan = plan
	for i, text := range texts {
		state, err := child.Start(Object{"text": text})
		if err != nil {
			return s, err
		}
		id := w.ID()
		_, err = w.tx.Exec(w.ctx, "INSERT INTO wf.runs(tenant,ns,id,release_id,business_key,input,state,snapshot) VALUES($1,$2,$3,$4,$5,$6,$7,$8)", t, ns, id, release, id, state.Input, state.Status, state)
		if err != nil {
			return s, err
		}
		_, err = w.tx.Exec(w.ctx, "INSERT INTO wf.children VALUES($1,$2,$3,$4,$5,$6)", t, ns, w.run, v.ID, i, id)
		if err != nil {
			return s, err
		}
		if err = w.persist(w.ctx, w.tx, w.p, id, kernel.State{}, state); err != nil {
			return s, err
		}
		w.event(&s, "CHILD_STARTED", Object{"visit": v.ID, "index": i, "child": id})
	}
	return s, w.timer(v, "children", n.Timeout(), "")
}

func (w transition) children(s kernel.State, timeout bool) (kernel.State, error) {
	rows, err := w.tx.Query(w.ctx, `SELECT c.ordinal,r.id,r.state,r.snapshot->'Summary' FROM wf.children c JOIN wf.runs r
 ON (r.tenant,r.ns,r.id)=(c.tenant,c.ns,c.child_id) WHERE c.tenant=$1 AND c.ns=$2 AND c.run_id=$3 AND c.visit_id=$4 ORDER BY c.ordinal FOR UPDATE OF r`, w.p.Tenant, w.p.Namespace, w.run, s.Pending)
	if err != nil {
		return s, err
	}
	type result struct {
		Index     int
		ID, State string
		Output    json.RawMessage
	}
	children, err := pgx.CollectRows(rows, pgx.RowToStructByPos[result])
	if err != nil {
		return s, err
	}
	v := s.Visits[s.Pending]
	n := compiler.Node(w.reducer.Plan.Step(v.Node))
	count := 1
	if n.Kind == "map" {
		count = len(v.Input["items"].([]any))
	}
	if len(children) != count {
		return w.reducer.Block(s, "MISSING_CHILD"), nil
	}
	results := make([]Object, count)
	failed := false
	for i, c := range children {
		if c.Index != i {
			return w.reducer.Block(s, "MISSING_CHILD"), nil
		}
		if c.State != "COMPLETED" {
			if c.State == "RUNNING" && !timeout {
				return s, kernel.ErrConflict
			}
			failed = true
			w.event(&s, "CHILD_FAILED", Object{"visit": v.ID, "index": i, "status": c.State})
			continue
		}
		if err = json.Unmarshal(c.Output, &results[i]); err != nil {
			return s, err
		}
	}
	if failed {
		if err = w.cancelChildren(v.ID); err != nil {
			return s, err
		}
		return w.reducer.Block(s, "CHILD_FAILED"), nil
	}
	if n.Kind == "call" {
		return w.resume(s, "ok", results[0])
	}
	return w.resume(s, "ok", Object{"results": results})
}

func (w transition) cancelChildren(visit string) error {
	rows, err := w.tx.Query(w.ctx, "SELECT child_id FROM wf.children WHERE tenant=$1 AND ns=$2 AND run_id=$3 AND visit_id=$4 ORDER BY ordinal", w.p.Tenant, w.p.Namespace, w.run, visit)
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
		if r.state.Status != "RUNNING" {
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
	err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM wf.children c LEFT JOIN wf.timers t
 ON (t.tenant,t.ns,t.run_id,t.visit_id)=(c.tenant,c.ns,c.run_id,c.visit_id) AND t.kind='children'
 WHERE c.tenant=$1 AND c.ns=$2 AND c.child_id=$3 AND (t.id IS NULL OR t.cancelled OR t.fired_at IS NOT NULL OR t.due_at<=$4))`, p.Tenant, p.Namespace, run, db.now()).Scan(&closed)
	if err != nil {
		return err
	}
	if closed {
		return ErrStale
	}
	return nil
}
