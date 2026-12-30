package store

import (
	"context"
	"errors"

	"example.com/tessora/internal/kernel"

	"github.com/jackc/pgx/v5"
)

// One statement snapshot for all generations below this root segment. Never
// expose a binding, task payload, actor, signal correlation or lease token.
func (db Store) executionTree(ctx context.Context, tx pgx.Tx, p Principal, root string) (Object, error) {
	rows, err := tx.Query(ctx, `WITH RECURSIVE tree(id,parent,visit,ordinal,generation,depth,current,open,held) AS (
 SELECT $3::text,''::text,''::text,0,0,0,true,true,false
 UNION ALL
 SELECT c.child_id,c.run_id,c.visit_id,c.ordinal::int,c.generation::int,x.depth+1,
 x.current AND `+latestChild+`,
 x.open AND COALESCE(t.due_at>$4 AND NOT t.cancelled AND t.fired_at IS NULL,false)
 AND parent.state IN ('WAITING','RUNNING','COMPENSATING'),
 COALESCE(t.restart_pending,false)
 FROM tree x JOIN wf.children c ON c.tenant=$1 AND c.ns=$2 AND c.run_id=x.id
 JOIN wf.runs parent ON (parent.tenant,parent.ns,parent.id)=(c.tenant,c.ns,c.run_id)
 LEFT JOIN wf.timers t ON (t.tenant,t.ns,t.run_id,t.visit_id)=(c.tenant,c.ns,c.run_id,c.visit_id) AND t.kind='children'
 WHERE x.depth<9)
 SELECT x.id,x.parent,x.visit,x.ordinal,x.generation,x.depth,x.current,
 r.state,r.revision,r.release_id,r.service_run,
 COALESCE((SELECT h.payload->>'code' FROM wf.history h WHERE h.tenant=$1 AND h.ns=$2 AND h.run_id=x.id
 AND h.event_type='INCIDENT_OPENED' ORDER BY h.sequence DESC LIMIT 1),''),
 x.current AND x.open AND x.held AND r.state='INCIDENT' AND EXISTS(
 SELECT FROM wf.tasks f JOIN wf.attempts a ON (a.tenant,a.ns,a.task_id,a.epoch)=(f.tenant,f.ns,f.id,f.epoch)
 WHERE f.tenant=$1 AND f.ns=$2 AND f.run_id=x.id AND f.state='FAILED' AND a.disposition='failure'),
 COALESCE((SELECT jsonb_agg(jsonb_build_object('kind',t.kind,'awaitsSignal',t.correlation IS NOT NULL,'visit',t.visit_id,'due',t.due_at,'restartPending',t.restart_pending) ORDER BY t.due_at,t.id)
 FROM wf.timers t WHERE t.tenant=$1 AND t.ns=$2 AND t.run_id=x.id AND NOT t.cancelled AND t.fired_at IS NULL),'[]'),
 COALESCE((SELECT jsonb_agg(jsonb_build_object('visit',a.visit_id,'state',a.status,'due',a.due_at) ORDER BY a.id)
 FROM wf.human_task a WHERE a.tenant=$1 AND a.ns=$2 AND a.run_id=x.id AND a.status IN ('PENDING','CLAIMED')),'[]'),
 COALESCE((SELECT jsonb_agg(jsonb_build_object('visit',f.visit_id,'state',f.state,'epoch',f.epoch,'expires',a.expires_at) ORDER BY f.id)
 FROM wf.tasks f LEFT JOIN wf.attempts a ON (a.tenant,a.ns,a.task_id,a.epoch)=(f.tenant,f.ns,f.id,f.epoch)
 WHERE f.tenant=$1 AND f.ns=$2 AND f.run_id=x.id AND f.state IN ('QUEUED','RUNNING')),'[]'),
 COALESCE(jsonb_array_length(r.snapshot->'Undo'),0),COALESCE(r.snapshot->>'AfterUndo','')
 FROM tree x JOIN wf.runs r ON r.tenant=$1 AND r.ns=$2 AND r.id=x.id
 ORDER BY x.depth,x.parent,x.visit,x.ordinal,x.generation LIMIT 514`, p.Tenant, p.Namespace, root, db.now())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := Object{"root": root}
	nodes := []Object{}
	targets := []string{}
	seen := map[string]bool{}
	for rows.Next() {
		var id, parent, visit, state, release, code, after string
		var ordinal, gen, depth, rev, undo int
		var current, service, held bool
		var timers, human, work []Object
		if e := rows.Scan(&id, &parent, &visit, &ordinal, &gen, &depth, &current, &state, &rev, &release, &service, &code, &held, &timers, &human, &work, &undo, &after); e != nil {
			return nil, e
		}
		if service || seen[id] || depth > 8 || len(nodes) >= 513 {
			return nil, ErrEvidence
		}
		seen[id] = true
		if id == root {
			out["revision"] = rev
			out["canCancel"] = state == "RUNNING" || state == "WAITING" || state == "PAUSED" || state == "PAUSING"
			out["canPause"] = state == "RUNNING" || state == "WAITING"
			out["canResume"] = state == "PAUSED"
		}
		if held && code == "TASK_FAILED" {
			targets = append(targets, id)
		}
		nodes = append(nodes, Object{"id": id, "parent": parent, "visit": visit, "ordinal": ordinal, "generation": gen, "depth": depth, "current": current, "state": state, "revision": rev, "release": release, "incident": code, "timers": timers, "humanTasks": human, "work": work, "undoDepth": undo, "afterUndo": after})
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if !seen[root] {
		return nil, ErrHidden
	}
	out["nodes"] = nodes
	out["restartTargets"] = targets
	return out, nil
}

// Resolve immutable edges first. Take run locks strictly root to leaf.
// The failed run ID names one ordinal and generation, never a replacement
// plan or a mutable index. Inactive ancestors and superseded edges fail shut.
func (db Store) restartLeaf(ctx context.Context, tx pgx.Tx, p Principal, root string, r locked, target string, data Object) (kernel.State, string, error) {
	var path []string
	err := tx.QueryRow(ctx, `WITH RECURSIVE path(id,ids) AS (
 SELECT $4::text,ARRAY[$4::text]
 UNION ALL SELECT c.run_id,c.run_id || x.ids FROM path x JOIN wf.children c
 ON (c.tenant,c.ns,c.child_id)=($1,$2,x.id)
 WHERE cardinality(x.ids)<=8 AND `+latestChild+`)
 SELECT ids FROM path WHERE id=$3 AND cardinality(ids)>1`, p.Tenant, p.Namespace, root, target).Scan(&path)
	if errors.Is(err, pgx.ErrNoRows) {
		return r.state, "", kernel.ErrConflict
	}
	if err != nil {
		return r.state, "", err
	}
	rootState := r.state
	for j, id := range path[:len(path)-1] {
		if j > 0 {
			r, err = lockRun(ctx, tx, p, id)
			if err != nil {
				return rootState, "", err
			}
		}
		s := r.state
		plan, e := db.readPlan(ctx, tx, p, r.release, s.Digest)
		if e != nil {
			return rootState, "", e
		}
		w := db.transition(ctx, tx, p, id, plan)
		var visit string
		err = tx.QueryRow(ctx, `SELECT visit_id FROM wf.children c WHERE tenant=$1 AND ns=$2 AND run_id=$3 AND child_id=$4 AND `+latestChild, p.Tenant, p.Namespace, id, path[j+1]).Scan(&visit)
		if err != nil {
			return rootState, "", err
		}
		v := s.Visits[visit]
		if s.Service != "" || v.ID != visit || (!s.Waiting(visit) && !(s.Status == "COMPENSATING" && s.Pending == visit && v.State == "WAITING")) {
			return rootState, "", kernel.ErrConflict
		}
		if j == len(path)-2 {
			if s.Status == "COMPENSATING" {
				return rootState, "", kernel.ErrConflict
			}
			if err = db.checkWindow(ctx, tx, p, target); err != nil {
				if err == ErrStale {
					return rootState, "", kernel.ErrConflict
				}
				return rootState, "", err
			}
			s.Pending = visit
			db.event(&s, "CHILD_RESTART_AUTHORIZED", data)
			next, e := w.restart(s, target)
			if e != nil {
				return rootState, "", e
			}
			child, ok := next.Events[len(next.Events)-1].Data["child"].(string)
			if !ok {
				return rootState, "", ErrEvidence
			}
			// Batch verification and acquiring a sibling lock can take time.
			if e = db.checkWindow(ctx, tx, p, child); e != nil {
				if errors.Is(e, ErrStale) {
					return rootState, "", kernel.ErrConflict
				}
				return rootState, "", e
			}
			next.SelectWait()
			if j == 0 {
				return next, child, nil
			}
			if err = db.persist(ctx, tx, p, id, r.state, next); err != nil {
				return rootState, "", err
			}
			db.event(&rootState, "DESCENDANT_RESTARTED", Object{"parent": id, "previous": target, "child": child, "authorization": data})
			return rootState, child, nil
		}
		n := plan.Node(v.Node)
		if s.Status == "COMPENSATING" {
			if len(s.Undo) == 0 {
				return rootState, "", ErrEvidence
			}
			stack, e := w.checkedStack(s)
			if e != nil {
				return rootState, "", e
			}
			top := stack[len(stack)-1]
			if v.Node != "$undo/"+top.Node || v.Ordinal != top.Ordinal {
				return rootState, "", ErrEvidence
			}
			n = plan.Node(top.Node)
			n.ID = v.Node
			n.Uses = n.Compensate
			n.InheritCase = false
		}
		if !n.Control || (n.Kind != "call" && n.Kind != "map") {
			return rootState, "", kernel.ErrConflict
		}
		if e = w.verifyBatch(s, v, n); e != nil {
			return rootState, "", e
		}
	}
	return rootState, "", kernel.ErrConflict
}
