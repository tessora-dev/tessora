package store

import (
	"context"
	"encoding/json"
	"example.com/tessora/internal/compiler"
	"example.com/tessora/internal/kernel"
	"github.com/jackc/pgx/v5"
	"reflect"
)

const maxTreeVisits = 8192

func liveChild(status string) bool {
	switch status {
	case "RUNNING", "WAITING", "PAUSING", "PAUSED":
		return true
	}
	return false
}

// Expressions are fixed SQL fragments from Tick and checkWindow. Never
// acquire an ancestor row lock while holding a descendant.
func closedWindow(run, now string) string {
	return `EXISTS(WITH RECURSIVE lineage(run_id,visit_id) AS (
 SELECT run_id,visit_id FROM wf.children WHERE tenant=$1 AND ns=$2 AND child_id=` + run + `
 UNION SELECT c.run_id,c.visit_id FROM wf.children c JOIN lineage a ON c.child_id=a.run_id WHERE c.tenant=$1 AND c.ns=$2)
 SELECT 1 FROM lineage a LEFT JOIN wf.timers deadline ON deadline.tenant=$1 AND deadline.ns=$2
 AND deadline.run_id=a.run_id AND deadline.visit_id=a.visit_id AND deadline.kind='children'
 WHERE deadline.id IS NULL OR deadline.cancelled OR deadline.fired_at IS NOT NULL OR deadline.due_at<=` + now + `)`
}

func (db Store) dependency(ctx context.Context, tx pgx.Tx, p Principal, digest string) (string, *compiler.Plan, error) {
	id, plan, err := db.pinnedChild(ctx, tx, p, digest)
	if err == errReaderMissing || err == errBrokenPin {
		return "", nil, kernel.ErrConflict
	}
	return id, plan, err
}

func (db Store) pinnedChild(ctx context.Context, tx pgx.Tx, p Principal, digest string) (string, *compiler.Plan, error) {
	var id string
	err := tx.QueryRow(ctx, `SELECT id FROM wf.releases WHERE tenant=$1 AND ns=$2 AND digest=$3 AND graph->>'kind'='Workflow'`, p.Tenant, p.Namespace, digest).Scan(&id)
	if err == pgx.ErrNoRows {
		return "", nil, ErrHidden
	}
	if err != nil {
		return "", nil, err
	}
	plan, err := db.readPlan(ctx, tx, p, id, digest)
	return id, plan, err
}

// Charge every possible child, including loop iterations and repeated edges
// to the same digest. Only admission checks retirement, never an existing run.
func (db Store) admitTree(ctx context.Context, tx pgx.Tx, p Principal, root *compiler.Plan) error {
	return db.admitGraphs(ctx, tx, p, root, nil)
}
func (db Store) admitGraphs(ctx context.Context, tx pgx.Tx, p Principal, root *compiler.Plan, rule *Trigger) error {
	plans := map[string]*compiler.Plan{}
	remaining, visits := 513, maxTreeVisits
	text := false
	var walk func(*compiler.Plan, int, int, bool, bool) error
	walk = func(plan *compiler.Plan, depth, weight int, typedPath, undo bool) error {
		if undo && !plan.PureHandler() {
			return ErrDenied
		}
		if depth > 0 && len(plan.Artifacts()) != 0 {
			return ErrDenied
		}
		if rule != nil {
			if !rule.Workflow && !plan.Triggerable() || rule.Workflow && !plan.TriggerWorkflow(rule.Case) {
				return ErrDenied
			}
		}
		builtins := plan.BuiltinChildren()
		// Legacy standalone graphs retain their original visit limit.
		if depth == 0 && len(plan.Dependencies()) == 0 {
			builtins = 0
		}
		remaining -= weight * (1 + builtins)
		visits -= weight * (plan.VisitBudget() + 2*builtins)
		if depth > 8 || remaining < 0 || visits < 0 {
			return kernel.ErrInput
		}
		err := plan.CheckCancellation(depth > 0 || rule != nil, func(assign string) bool { return db.Pack.CompareOnApproval(db.Pack.AssignmentKind(assign)) })
		if err != nil {
			return err
		}
		text = text || usesText(plan.Lock())
		for digest, count := range plan.Dependencies() {
			child := plans[digest]
			if child == nil {
				id, pinned, err := db.dependency(ctx, tx, p, digest)
				if err != nil {
					return err
				}
				if err = activeRelease(ctx, tx, p, id); err != nil {
					return err
				}
				plans[digest] = pinned
				child = pinned
			}
			if !plan.AcceptsChild(child) || (rule != nil || !typedPath) && plan.RestartTarget(digest) {
				return kernel.ErrInput
			}
			if plan.RestartTarget(digest) && (!db.WorkflowRecovery || child.Extended() && (plan.ControlVariables() == nil || !child.RestartableLeaf())) {
				return ErrDenied
			}
			if err := walk(child, depth+1, weight*count, typedPath && plan.StableDependency(digest), undo || plan.TypedHandler(digest)); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk(root, 0, 1, true, false); err != nil {
		return err
	}
	if text {
		return requireText(ctx, tx, p, true, false)
	}
	return nil
}

func childInput(plan *compiler.Plan, parent Object, item any) (Object, bool) {
	raw, err := json.Marshal(item)
	var input Object
	if err != nil || len(raw) > 64<<10 || json.Unmarshal(raw, &input) != nil || input == nil {
		return nil, false
	}
	// Never let a map item or a worker nominate a different case.
	for _, k := range []string{"caseId", "revision"} {
		if v, exists := input[k]; exists && !reflect.DeepEqual(v, parent[k]) {
			return nil, false
		}
		if plan.Extended() && parent["caseId"] != nil {
			input[k] = parent[k]
		}
	}
	return input, plan.AcceptsStart(input)
}
