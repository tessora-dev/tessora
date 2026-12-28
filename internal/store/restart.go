package store

import (
	"reflect"
	"strings"

	"example.com/tessora/internal/compiler"
	"example.com/tessora/internal/kernel"
	"github.com/jackc/pgx/v5"
)

// A replacement never updates a previous child, attempt or result.
const latestChild = `NOT EXISTS(SELECT FROM wf.children newer WHERE
 (newer.tenant,newer.ns,newer.run_id,newer.visit_id,newer.ordinal)=
 (c.tenant,c.ns,c.run_id,c.visit_id,c.ordinal) AND newer.generation>c.generation)`

type failedChild struct {
	Index, Generation int
	ID                string
}

// Hold the barrier only for explicitly failed pure tasks. A business
// rejection, ambiguous outcome or exhausted budget closes the entire gate.
func (w transition) failures(v kernel.Visit, limit int) ([]failedChild, error) {
	rows, err := w.tx.Query(w.ctx, `SELECT c.ordinal,c.generation,c.child_id FROM wf.children c JOIN wf.runs r
 ON (r.tenant,r.ns,r.id)=(c.tenant,c.ns,c.child_id)
 WHERE c.tenant=$1 AND c.ns=$2 AND c.run_id=$3 AND c.visit_id=$4 AND r.state<>'COMPLETED' AND `+latestChild+`
 ORDER BY c.ordinal FOR UPDATE OF r`, w.p.Tenant, w.p.Namespace, w.run, v.ID)
	if err != nil {
		return nil, err
	}
	failed, err := pgx.CollectRows(rows, pgx.RowToStructByPos[failedChild])
	if err != nil {
		return nil, err
	}
	for _, f := range failed {
		if f.Generation >= limit {
			return nil, nil
		}
		r, err := lockRun(w.ctx, w.tx, w.p, f.ID)
		if err != nil {
			return nil, err
		}
		s := r.state
		if s.Status != "INCIDENT" || len(s.Events) == 0 || s.Service != "" {
			return nil, nil
		}
		last := s.Events[len(s.Events)-1]
		task, _ := last.Data["taskId"].(string)
		if last.Type != "INCIDENT_OPENED" || last.Data["code"] != "TASK_FAILED" || s.Tasks[task].State != "FAILED" {
			return nil, nil
		}
		var confirmed bool
		err = w.tx.QueryRow(w.ctx, `SELECT EXISTS(SELECT FROM wf.history h JOIN wf.tasks t USING(tenant,ns,run_id)
 JOIN wf.attempts a ON (a.tenant,a.ns,a.task_id,a.epoch)=(t.tenant,t.ns,t.id,t.epoch)
 WHERE h.tenant=$1 AND h.ns=$2 AND h.run_id=$3 AND h.id=$4 AND h.sequence=$5
 AND h.event_type='INCIDENT_OPENED' AND h.payload->>'code'='TASK_FAILED' AND h.payload->>'taskId'=t.id
 AND t.id=$6 AND t.state='FAILED' AND a.disposition='failure')`, w.p.Tenant, w.p.Namespace, f.ID, last.ID, len(s.Events), task).Scan(&confirmed)
		if err != nil {
			return nil, err
		}
		if !confirmed {
			return nil, ErrEvidence
		}
	}
	return failed, nil
}

func (w transition) holdFailure(s kernel.State, timer string) (kernel.State, bool, error) {
	v := s.Visits[s.Pending]
	failed, err := w.failures(v, w.reducer.Plan.Step(v.Node).Restarts)
	if err != nil || len(failed) == 0 {
		return s, false, err
	}
	_, err = w.tx.Exec(w.ctx, "UPDATE wf.timers SET restart_pending=true WHERE tenant=$1 AND ns=$2 AND id=$3", w.p.Tenant, w.p.Namespace, timer)
	if err != nil {
		return s, false, err
	}
	for _, f := range failed {
		w.event(&s, "CHILD_RESTART_REQUIRED", Object{"visit": v.ID, "child": f.ID, "index": f.Index, "generation": f.Generation})
	}
	return s, true, nil
}

func (w transition) restart(s kernel.State, target string) (kernel.State, error) {
	v := s.Visits[s.Pending]
	n := compiler.Node(w.reducer.Plan.Step(v.Node))
	if s.Status != "WAITING" || v.State != "WAITING" || n.Restarts == 0 {
		return s, kernel.ErrConflict
	}
	if err := w.verifyBatch(s, v, n); err != nil {
		return s, err
	}
	failed, err := w.failures(v, n.Restarts)
	if err != nil {
		return s, err
	}
	for _, f := range failed {
		if f.ID != target {
			continue
		}
		digest := strings.TrimPrefix(n.Uses, "release:")
		id, plan, err := w.pinnedChild(w.ctx, w.tx, w.p, digest)
		if err != nil {
			return s, err
		}
		if (plan.Extended() && (!n.Control || !plan.RestartableLeaf())) || digest != w.reducer.Plan.Lock()[n.Uses] {
			return s, ErrDenied
		}
		if usesText(plan.Lock()) {
			if err = requireText(w.ctx, w.tx, w.p, true, false); err != nil {
				return s, err
			}
		}
		old, err := lockRun(w.ctx, w.tx, w.p, target)
		if err != nil {
			return s, err
		}
		item := v.Input["input"]
		if n.Kind == "map" {
			items, ok := v.Input["items"].([]any)
			if !ok || f.Index < 0 || f.Index >= len(items) {
				return s, ErrEvidence
			}
			item = items[f.Index]
		} else if n.Kind != "call" || f.Index != 0 {
			return s, ErrEvidence
		}
		input, ok := invocationInput(n, plan, s.Input, item)
		normalized := input
		execution := ""
		if n.Control && ok {
			normalized, ok = plan.NormalizeStart(input)
			if old.state.Control != nil {
				execution = old.state.Control.Execution
			}
		}
		if !ok || id != old.release || old.state.Digest != digest || !reflect.DeepEqual(normalized, old.state.Input) {
			return s, ErrEvidence
		}
		tag, err := w.tx.Exec(w.ctx, `UPDATE wf.timers SET restart_pending=false WHERE tenant=$1 AND ns=$2 AND run_id=$3 AND visit_id=$4
 AND kind='children' AND restart_pending AND fired_at IS NULL AND NOT cancelled AND due_at>$5`, w.p.Tenant, w.p.Namespace, w.run, v.ID, w.now())
		if err != nil {
			return s, err
		}
		if tag.RowsAffected() != 1 {
			return s, kernel.ErrConflict
		}
		w.event(&s, "CHILD_RESTARTED", Object{"visit": v.ID, "previous": target, "index": f.Index, "generation": f.Generation + 1})
		return w.launchGeneration(s, n, v, plan, id, []Object{input}, f.Index, f.Generation+1, execution)
	}
	return s, kernel.ErrConflict
}
