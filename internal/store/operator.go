package store

import (
	"context"
	"encoding/json"
	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/registry"
	"github.com/jackc/pgx/v5"
	"regexp"
)

type RecoveryCommand struct {
	Percent   *int   `json:"percent,omitempty"`
	Job       string `json:"job,omitempty"`
	After     string `json:"after,omitempty"`
	From      *int   `json:"from,omitempty"`
	Through   *int   `json:"through,omitempty"`
	Limit     int    `json:"limit,omitempty"`
	Cursor    string `json:"cursor,omitempty"`
	Keep      *int   `json:"keep,omitempty"`
	Release   string `json:"release,omitempty"`
	Action    string `json:"action"`
	Target    string `json:"target,omitempty"`
	Revision  int    `json:"revision,omitempty"`
	Reason    string `json:"reason,omitempty"`
	Reference string `json:"reference,omitempty"`
}

// proposed reports whether a review by two people was ever opened on the run.
func proposed(s kernel.State) bool {
	for _, event := range s.Events {
		if event.Type == reviewProposed {
			return true
		}
	}
	return false
}

var ticket = regexp.MustCompile(`^[A-Z][A-Z0-9]{1,15}-[0-9]{1,20}$`)

// Only the authenticated operator can act. Never accept an actor, a result,
// a replacement plan, or a payment receipt from a recovery request.
func (db Store) RecoverWorkflow(ctx context.Context, scope Principal, c Credentials, run, key string, cmd RecoveryCommand) (any, error) {
	if !db.WorkflowRecovery {
		return nil, ErrHidden
	}
	batch := upgradeAction(cmd.Action)
	if batch || cmd.Percent != nil || cmd.Job != "" || cmd.After != "" || cmd.Action == "lineage" || cmd.Action == "previewUpgrade" || cmd.Action == "tree" || cmd.From != nil || cmd.Through != nil || cmd.Limit != 0 || cmd.Cursor != "" || cmd.Action == "segments" || cmd.Action == "events" || cmd.Action == "compactBatch" || cmd.Action == "abortBatch" || cmd.Keep != nil || cmd.Action == "trace" || cmd.Action == "compact" || cmd.Action == "migrate" || cmd.Action == "continue" || cmd.Action == "retry" {
		var body any = cmd
		if cmd.Action == "setTraffic" {
			// Revision zero is the explicit compare-and-set for a new route.
			body = struct {
				RecoveryCommand
				Revision int `json:"revision"`
			}{cmd, cmd.Revision}
		}
		raw, e := json.Marshal(body)
		if e != nil || !registry.Decode("recoverWorkflow", raw, &RecoveryCommand{}) {
			return nil, kernel.ErrInput
		}
	}
	return db.access(ctx, scope, c, "recoverWorkflow", run, func(tx pgx.Tx, i identity) (any, error) {
		p := i.Principal
		rules := db.IncidentRules()
		if !rules.Operator(p.Role) || scope.Pool != "" {
			return nil, ErrDenied
		}
		if key == "" || len(key) > 128 {
			return nil, kernel.ErrInput
		}
		var owner string
		var child, service bool
		err := tx.QueryRow(ctx, `SELECT `+initiatorSQL+`,EXISTS(SELECT FROM wf.runs WHERE tenant=$1 AND ns=$2 AND id=$3 AND service_run),EXISTS(SELECT FROM wf.children WHERE tenant=$1 AND ns=$2 AND child_id=$3)
 FROM wf.history h WHERE tenant=$1 AND ns=$2 AND run_id=$3 AND sequence=1`, p.Tenant, p.Namespace, run).Scan(&owner, &service, &child)
		if err != nil {
			return nil, err
		}
		if owner == p.Actor && !rules.Own() || child || service {
			return nil, ErrDenied
		}
		if batch {
			out, e := db.upgrade(ctx, tx, i, run, key, cmd)
			if e == nil && !db.now().Before(i.expiry) {
				return nil, ErrUnauthenticated
			}
			return out, e
		}
		if cmd.Action == "tree" {
			view, e := db.executionTree(ctx, tx, p, run)
			if e != nil {
				return nil, e
			}
			if !db.now().Before(i.expiry) {
				return nil, ErrUnauthenticated
			}
			return view, nil
		}
		if cmd.Action == "lineage" || cmd.Action == "segments" || cmd.Action == "events" {
			page, e := db.readPage(ctx, tx, p, run, owner, cmd)
			if e != nil {
				return nil, e
			}
			if !db.now().Before(i.expiry) {
				return nil, ErrUnauthenticated
			}
			return page, nil
		}
		retention := cmd.Action == "compact" || cmd.Action == "compactBatch" || cmd.Action == "abortBatch"
		if cmd.Action == "trace" {
			chain, e := traceChain(ctx, tx, p, run, owner, false)
			if e != nil {
				return nil, e
			}
			if !db.now().Before(i.expiry) {
				return nil, ErrUnauthenticated
			}
			return chain, nil
		}
		mode := fullHistory
		if cmd.Action == "previewUpgrade" || cmd.Action == "continue" || cmd.Action == "migrate" || cmd.Action == "status" {
			mode = cutHistory
		}
		r, err := lockState(ctx, tx, p, run, mode)
		if err != nil {
			return nil, err
		}
		s := r.state
		if s.Service != "" {
			return nil, ErrDenied
		}
		if cmd.Action == "previewUpgrade" {
			if cmd.Revision != r.revision || cmd.Target != s.Pending || !s.Waiting(cmd.Target) {
				return nil, kernel.ErrConflict
			}
			old, e := db.loadPlan(ctx, tx, p, r.release)
			if e != nil {
				return nil, e
			}
			next, e := db.loadPlan(ctx, tx, p, cmd.Release)
			if e != nil {
				return nil, e
			}
			issues := old.UpgradeIssues(next, s.Visits[cmd.Target].Node, s.Counts())
			issue := ""
			if len(issues) > 0 {
				issue = issues[0]
			}
			if issue == "" {
				// Exercise the actual transfer (including timer and history guards).
				// No successor, command receipt or reservation survives the probe.
				sp, e := tx.Begin(ctx)
				if e != nil {
					return nil, e
				}
				cmd.Action, cmd.Reason, cmd.Reference = "migrate", "version_upgrade", "PREVIEW-0"
				_, e = db.checkpointRun(ctx, sp, p, run, owner, r, cmd)
				if rollback := sp.Rollback(ctx); rollback != nil {
					return nil, rollback
				}
				if e == kernel.ErrConflict {
					issue = "unsafe_checkpoint"
					issues = []string{issue}
				} else if e != nil {
					return nil, e
				}
			}
			if !db.now().Before(i.expiry) {
				return nil, ErrUnauthenticated
			}
			return Object{"compatible": issue == "", "issue": issue, "issues": issues, "revision": r.revision}, nil
		}
		if cmd.Action == "status" {
			out := Object{"revision": r.revision, "status": s.Status}
			if s.Segment != nil {
				out["previous"] = s.Segment.Previous
				out["generation"] = s.Segment.Number
				out["retries"] = s.Segment.Retries
			}
			if r.continuedNext != "" {
				out["next"] = r.continuedNext
			}
			if len(s.Events) > 0 {
				last := s.Events[len(s.Events)-1]
				if last.Type == "SEGMENT_CLOSED" {
					out["next"] = last.Data["next"]
				}
				if s.Status == "INCIDENT" && last.Type == "INCIDENT_OPENED" && last.Data["code"] == "TASK_FAILED" {
					out["failedTask"] = last.Data["taskId"]
				}
			}
			if s.Status == "WAITING" {
				out["pendingVisit"] = s.Pending
			}
			if db.ReconciliationKey == "" && s.Status == "INCIDENT" && len(s.Undo) > 0 {
				out["waiverTarget"] = s.Undo[len(s.Undo)-1].Visit
			}
			if db.ReconciliationKey == "" && s.Status == "INCIDENT" && len(s.Undo) == 0 && rules.Alone(IncidentClose) {
				if event, e := opening(s); e == nil {
					out["closeTarget"] = event.ID
				}
			}
			if s.Status == "WAITING" {
				rows, e := tx.Query(ctx, `SELECT c.child_id FROM wf.children c JOIN wf.timers t USING(tenant,ns,run_id,visit_id)
 JOIN wf.runs r ON (r.tenant,r.ns,r.id)=(c.tenant,c.ns,c.child_id)
 WHERE c.tenant=$1 AND c.ns=$2 AND c.run_id=$3 AND c.visit_id=$4 AND t.kind='children'
 AND t.restart_pending AND NOT t.cancelled AND t.fired_at IS NULL AND t.due_at>$5
 AND r.state='INCIDENT' AND `+latestChild+` ORDER BY c.ordinal`, p.Tenant, p.Namespace, run, s.Pending, db.now())
				if e != nil {
					return nil, e
				}
				ids, e := pgx.CollectRows(rows, pgx.RowTo[string])
				if e != nil {
					return nil, e
				}
				out["restartTargets"] = ids
			}
			return out, nil
		}
		if cmd.Revision < 1 || cmd.Target == "" || !ticket.MatchString(cmd.Reference) {
			return nil, kernel.ErrInput
		}
		src, _ := registry.Digest([]string{"recoverWorkflow", p.Actor, run})
		digest, err := registry.Digest(cmd)
		if err != nil {
			return nil, kernel.ErrInput
		}
		var previous string
		var raw json.RawMessage
		err = tx.QueryRow(ctx, "SELECT digest,disposition FROM wf.inbox WHERE tenant=$1 AND ns=$2 AND source=$3 AND id=$4", p.Tenant, p.Namespace, src, key).Scan(&previous, &raw)
		if err == nil {
			if previous != digest {
				return nil, ErrReused
			}
			return raw, nil
		}
		if err != pgx.ErrNoRows {
			return nil, err
		}
		if r.revision != cmd.Revision {
			return nil, kernel.ErrConflict
		}
		data := Object{"target": cmd.Target, "reason": cmd.Reason, "reference": cmd.Reference, "revision": cmd.Revision}
		out := Object{"revision": r.revision + 1, "action": cmd.Action}
		switch {
		case retention:
			if s.Status != "COMPLETED" {
				return nil, kernel.ErrConflict
			}
			apply := retainChain
			if cmd.Action != "compact" {
				apply = advanceBatch
			}
			if e := apply(ctx, tx, p, run, owner, cmd, out); e != nil {
				return nil, e
			}
			if !db.now().Before(i.expiry) {
				return nil, ErrUnauthenticated
			}
		case cmd.Action == "migrate" || cmd.Action == "continue" || cmd.Action == "retry":
			if stop, e := draining(ctx, tx, p, r.release); e != nil {
				return nil, e
			} else if stop {
				return nil, kernel.ErrConflict
			}
			id, e := db.checkpointRun(ctx, tx, p, run, owner, r, cmd)
			if e != nil {
				return nil, e
			}
			if !db.now().Before(i.expiry) {
				return nil, ErrUnauthenticated
			}
			out["next"] = id
			s.Status = "CONTINUED"
		case cmd.Action == "restart" && cmd.Reason == "transient_failure":
			if !rules.Alone(IncidentRestart) {
				return nil, ErrDenied
			}
			next, child, e := db.restartLeaf(ctx, tx, p, run, r, cmd.Target, data)
			if e != nil {
				return nil, e
			}
			if !db.now().Before(i.expiry) {
				return nil, ErrUnauthenticated
			}
			s = next
			out["child"] = child
		case cmd.Action == "waive" && cmd.Reason == "manual_reconciliation":
			if err := db.unreviewed(ctx, tx, p); err != nil {
				return nil, err
			}
			if proposed(s) || !rules.Alone(IncidentWaive) {
				return nil, ErrDenied
			}
			if s.Status != "INCIDENT" || len(s.Undo) == 0 || s.Undo[len(s.Undo)-1].Visit != cmd.Target {
				return nil, kernel.ErrConflict
			}
			// The incident and the original outcome remain intact. Do not arm
			// another handler or synthesize COMPENSATION_COMPLETED.
			s.Undo = s.Undo[:len(s.Undo)-1]
			db.event(&s, "COMPENSATION_WAIVED", data)
			out["remaining"] = len(s.Undo)
		case cmd.Action == "close" && cmd.Reason == "unrecoverable":
			// One operator ends a run that cannot be repaired. The review by
			// two people writes the same event with its proposal.
			if err := db.unreviewed(ctx, tx, p); err != nil {
				return nil, err
			}
			if proposed(s) || !rules.Alone(IncidentClose) {
				return nil, ErrDenied
			}
			if err := db.settled(ctx, tx, p, run, r); err != nil {
				return nil, err
			}
			if event, e := opening(s); e != nil || event.ID != cmd.Target {
				return nil, kernel.ErrConflict
			}
			if !db.now().Before(i.expiry) {
				return nil, ErrUnauthenticated
			}
			data["actor"] = p.Actor
			s.Status = "FAILED"
			s.AfterUndo = ""
			db.event(&s, "INCIDENT_CLOSED_FAILED", data)
			out["remaining"] = 0
		default:
			return nil, kernel.ErrInput
		}
		if !retention && s.Status != "CONTINUED" {
			if e := db.persist(ctx, tx, p, run, r.state, s); e != nil {
				return nil, e
			}
		}
		out["status"] = s.Status
		_, err = tx.Exec(ctx, "INSERT INTO wf.inbox(tenant,ns,source,id,digest,disposition) VALUES($1,$2,$3,$4,$5,$6)", p.Tenant, p.Namespace, src, key, digest, out)
		if err == nil && retention {
			// Bind the exact decision and before-image fingerprint to an append-only audit event.
			event := db.ID()
			_, err = tx.Exec(ctx, `INSERT INTO wf.audit(tenant,ns,event_id,actor,action,subject_ref,digest,outcome,rule_id,trace_id,at)
 VALUES($1,$2,$3,$4,'compactWorkflow',$5,$6,'allow','recovery/retention',$3,$7)`, p.Tenant, p.Namespace, event, p.Actor, hash(out["root"].(string)), digest, db.now())
		}
		return out, err
	})
}
