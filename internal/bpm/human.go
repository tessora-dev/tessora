package bpm

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"

	"time"

	"github.com/jackc/pgx/v5"

	"example.com/tessora/internal/interaction"
	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/registry"
	"example.com/tessora/internal/store"
)

// Assignment is a trusted workflow projection, never a client request.
type Assignment struct {
	Run, Visit, Kind, Requester, Unit, Amount, Currency, Document string
	CaseID                                                        string             `json:",omitempty"`
	Context                                                       store.Object       `json:",omitempty"`
	Actions                                                       []string           `json:",omitempty"`
	Release                                                       string             `json:",omitempty"`
	Source                                                        *store.DocumentRef `json:",omitempty"`
}

var ErrManager = errors.New("MISSING_MANAGER")

func OpenHuman(ctx context.Context, db store.Store, p store.Principal, a Assignment) (string, error) {
	if p.Pool != "" || a.Run == "" || a.Visit == "" || (a.CaseID == "" && (a.Document == "" || a.Requester == "" || a.Source != nil)) || a.Unit == "" || !db.Pack.ValidAssignment(a.Kind, a.Amount, a.Currency) {
		return "", kernel.ErrInput
	}

	id := db.ID()
	var incident bool
	err := db.Scoped(ctx, p, func(tx pgx.Tx) error {
		var e error
		incident, e = openHuman(ctx, db, tx, p, id, a)
		return e
	})
	if err != nil {
		return "", err
	}
	if incident {
		return id, ErrManager
	}
	return id, nil
}

func openHuman(ctx context.Context, db store.Store, tx pgx.Tx, p store.Principal, id string, a Assignment) (bool, error) {
	var incident bool
	err := func() error {
		if a.CaseID != "" {
			if err := bindCase(ctx, tx, p, &a); err != nil {
				return err
			}
		}
		digest, err := registry.Digest(a)
		if err != nil {
			return err
		}
		var manager string
		var revision int64
		err = tx.QueryRow(ctx, `SELECT coalesce(manager,''),revision FROM wf.member WHERE tenant=$1 AND ns=$2 AND actor=$3 AND unit=$4 AND active FOR SHARE`, p.Tenant, p.Namespace, a.Requester, a.Unit).Scan(&manager, &revision)
		if err != nil {
			return err
		}
		status, owner, group := "PENDING", "", a.Kind
		incident = false
		if a.Kind == "manager" {
			status, owner, group = "CLAIMED", manager, ""
			var ok bool
			err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM wf.member WHERE tenant=$1 AND ns=$2 AND actor=$3 AND role='manager' AND active FOR SHARE)`, p.Tenant, p.Namespace, manager).Scan(&ok)
			if err != nil {
				return err
			}
			if !ok || manager == a.Requester {
				status, owner, incident = "INCIDENT", "", true
			}
		}
		_, err = tx.Exec(ctx, `INSERT INTO wf.human_task VALUES($1,$2,$3,$4,$5,NULLIF($6,''),NULLIF($7,''),$8,1,$9,$10,$11,$12,$13)`,
			p.Tenant, p.Namespace, id, a.Run, a.Visit, owner, group, a.Kind, digest, db.Clock().Add(48*time.Hour), status, a, revision)
		return err
	}()
	return incident, err
}

// Card is the view that a channel adapter may show.
func (v TaskView) Card() interaction.View { return interaction.View(v) }

type TaskView struct {
	ID         string       `json:"id"`
	Status     string       `json:"status"`
	Revision   int64        `json:"revision"`
	Digest     string       `json:"evidenceDigest"`
	Actions    []string     `json:"actions"`
	Projection store.Object `json:"projection"`
}
type human struct {
	TaskView
	owner, group string
	escalated    bool
	source       int64
	evidence     Assignment
}
type qualification struct {
	represented, mandate, delegation    string
	mandateRevision, delegationRevision int64
	until                               time.Time
}

func loadHuman(ctx context.Context, tx pgx.Tx, i store.Identity, id string, write bool) (human, error) {
	var h human
	lock := " FOR SHARE"
	if write {
		lock = " FOR UPDATE"
	}
	err := tx.QueryRow(ctx, `SELECT id,status,revision,digest,coalesce(assignee,''),coalesce(candidate_group,''),source_revision,evidence,escalated
 FROM wf.human_task WHERE tenant=$1 AND ns=$2 AND id=$3`+lock, i.Tenant, i.Namespace, id).Scan(&h.ID, &h.Status, &h.Revision, &h.Digest, &h.owner, &h.group, &h.source, &h.evidence, &h.escalated)
	if err != nil {
		return h, err
	}
	a := h.evidence
	digest, err := registry.Digest(a)
	if err != nil || digest != h.Digest {
		return h, kernel.ErrConflict
	}
	h.Projection = store.Object{"requester": a.Requester, "document": a.Document, "amount": a.Amount, "currency": a.Currency, "unit": a.Unit}
	if a.CaseID != "" {
		if err := bindCase(ctx, tx, i.Principal, &a); err != nil {
			return h, err
		}
		if h.evidence.Source == nil || *a.Source != *h.evidence.Source || a.Requester != h.evidence.Requester {
			return h, kernel.ErrConflict
		}
		h.Projection["source"] = a.Source
	}
	h.Actions = []string{}
	if h.Status == "PENDING" {
		h.Actions = []string{"claim"}
	}
	if h.Status == "CLAIMED" {
		h.Actions = []string{"approve"}
		if len(a.Actions) > 0 {
			h.Actions = a.Actions
			h.Projection["release"] = a.Release
			h.Projection["context"] = a.Context
		}
	}
	return h, nil
}

// Re-read the requester, group or manager, mandate and direct delegation
// under shared locks. No transitive authority is inferred from a role.
func qualify(ctx context.Context, db store.Store, tx pgx.Tx, i store.Identity, h human) (qualification, error) {
	q := qualification{represented: i.Actor, until: i.Expiry()}
	a := h.evidence
	if !db.Pack.ValidAssignment(a.Kind, a.Amount, a.Currency) || i.Actor == a.Requester || h.Status == "INCIDENT" || h.Status == "CANCELLED" || !i.Allows(a.Kind, "read") {
		return q, store.ErrDenied
	}
	var manager string
	var rev int64
	err := tx.QueryRow(ctx, `SELECT coalesce(manager,''),revision FROM wf.member WHERE tenant=$1 AND ns=$2 AND actor=$3 AND unit=$4 AND active FOR SHARE`, i.Tenant, i.Namespace, a.Requester, a.Unit).Scan(&manager, &rev)
	if err == pgx.ErrNoRows {
		return q, store.ErrDenied
	}
	if err != nil {
		return q, err
	}
	if rev != h.source {
		return q, kernel.ErrConflict
	}
	if a.Kind != "manager" {
		if h.group != a.Kind || h.group != i.Role || (h.owner != "" && h.owner != i.Actor) {
			return q, store.ErrDenied
		}
		return q, nil
	}
	if h.escalated {
		former := manager
		err = tx.QueryRow(ctx, "SELECT coalesce(manager,'') FROM wf.member WHERE tenant=$1 AND ns=$2 AND actor=$3 AND active FOR SHARE", i.Tenant, i.Namespace, former).Scan(&manager)
		if err != nil {
			return q, err
		}
		if i.Actor == former || manager == former {
			return q, store.ErrDenied
		}
	}
	if manager == "" || manager != h.owner || manager == a.Requester {
		return q, store.ErrDenied
	}
	policy := db.Pack.HumanPolicy()
	if policy == nil {
		return q, store.ErrDenied
	}
	amount, valid := policy.Threshold(a.Amount, a.Currency)
	if !valid || amount < 0 {
		return q, store.ErrDenied
	}
	q.represented = manager
	// An ambiguous mandate is not a valid basis for a decision.
	rows, err := tx.Query(ctx, `SELECT a.id,a.end_at,a.revision FROM wf.authority a JOIN wf.member m
 ON (a.tenant,a.ns,a.principal)=(m.tenant,m.ns,m.actor)
 WHERE a.tenant=$1 AND a.ns=$2 AND a.principal=$3 AND m.active AND m.role='manager'
 AND a.action='approve' AND a.unit=$4 AND a.currency=$5 AND a.limit_minor>=$6
 AND a.start_at<=$7 AND $7<a.end_at FOR SHARE`, i.Tenant, i.Namespace, manager, a.Unit, a.Currency, amount, db.Clock())
	if err != nil {
		return q, err
	}
	q.mandate, q.mandateRevision, q.until, err = oneAuthority(rows, q.until)
	if err != nil || manager == i.Actor {
		return q, err
	}
	rows, err = tx.Query(ctx, `SELECT id,end_at,revision FROM wf.delegation WHERE tenant=$1 AND ns=$2
 AND represented=$3 AND delegate=$4 AND action='approve' AND unit=$5 AND currency=$6
 AND limit_minor>=$7 AND start_at<=$8 AND $8<end_at FOR SHARE`, i.Tenant, i.Namespace, manager, i.Actor, a.Unit, a.Currency, amount, db.Clock())
	if err != nil {
		return q, err
	}
	q.delegation, q.delegationRevision, q.until, err = oneAuthority(rows, q.until)
	return q, err
}

func oneAuthority(rows pgx.Rows, until time.Time) (string, int64, time.Time, error) {
	type authority struct {
		ID       string
		End      time.Time
		Revision int64
	}
	a, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[authority])
	if errors.Is(err, pgx.ErrNoRows) || errors.Is(err, pgx.ErrTooManyRows) {
		return "", 0, until, store.ErrDenied
	}
	if a.End.Before(until) {
		until = a.End
	}
	return a.ID, a.Revision, until, err
}

type HumanCommand struct {
	Revision                        int64
	Action, EvidenceDigest, Comment string
	Fields                          store.Object
}

func Human(ctx context.Context, db store.Store, p store.Principal, c store.Credentials, op, id, key, card string, cmd HumanCommand) (any, error) {
	return db.Access(ctx, p, c, op, id, func(tx pgx.Tx, i store.Identity) (any, error) {
		if op == "listHumanTasks" {
			rows, err := tx.Query(ctx, `SELECT id FROM wf.human_task WHERE tenant=$1 AND ns=$2 AND status IN ('PENDING','CLAIMED')
 AND (candidate_group=$3 OR assignment_reason='manager') ORDER BY id`, i.Tenant, i.Namespace, i.Role)
			if err != nil {
				return nil, err
			}
			ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
			if err != nil {
				return nil, err
			}
			views := []TaskView{}
			for _, id := range ids {
				h, err := loadHuman(ctx, tx, i, id, false)
				if err == kernel.ErrConflict || err == pgx.ErrNoRows {
					continue
				}
				if err != nil {
					return nil, err
				}
				if h.Status != "PENDING" && h.Status != "CLAIMED" {
					continue
				}
				_, err = qualify(ctx, db, tx, i, h)
				if err == store.ErrDenied || err == kernel.ErrConflict {
					continue
				}
				if err != nil {
					return nil, err
				}
				views = append(views, h.TaskView)
			}
			return views, nil
		}
		// Match the timer and cancellation lock order before taking the task lock.
		paused := false
		if op != "getHumanTask" {
			if op == "decide" && cmd.Fields == nil {
				cmd.Fields = store.Object{}
			}
			err := tx.QueryRow(ctx, `SELECT r.state='PAUSED' FROM wf.runs r JOIN wf.human_task h ON
 (r.tenant,r.ns,r.id)=(h.tenant,h.ns,h.run_id) WHERE h.tenant=$1 AND h.ns=$2 AND h.id=$3 FOR UPDATE OF r`, i.Tenant, i.Namespace, id).Scan(&paused)
			if err != nil && err != pgx.ErrNoRows {
				return nil, err
			}
		}
		h, err := loadHuman(ctx, tx, i, id, op != "getHumanTask")
		if err != nil {
			return nil, err
		}
		q, err := qualify(ctx, db, tx, i, h)
		if err != nil {
			return nil, err
		}
		if ref := h.evidence.Source; ref != nil && op != "claimHumanTask" {
			if _, err := db.ReadObject(ctx, ref.ObjectVersion, ref.Digest, ref.Size); err != nil {
				return nil, err
			}
		}
		if op == "getHumanTask" {
			return h.TaskView, nil
		}
		if op == "claimHumanTask" {
			cmd.Action = "claim"
		}
		if key == "" || !i.Allows(h.evidence.Kind, cmd.Action) {
			return nil, store.ErrDenied
		}
		policyDigest, err := registry.Digest([]any{i.Revision(), h.source, q.mandate, q.mandateRevision, q.delegation, q.delegationRevision})
		if err != nil {
			return nil, err
		}
		var boundRevision int64
		var boundAction string
		if card != "" {
			var expires time.Time
			err = tx.QueryRow(ctx, `SELECT expires_at,revision,action FROM wf.action_session WHERE tenant=$1 AND ns=$2 AND id=$3 AND auth_ref=$4 AND task_id=$5 AND digest=$6 AND policy_digest=$7`, i.Tenant, i.Namespace, card, i.Ref(), id, h.Digest, policyDigest).Scan(&expires, &boundRevision, &boundAction)
			if err == pgx.ErrNoRows {
				return nil, store.ErrDenied
			}
			if err != nil {
				return nil, err
			}
			if !db.Clock().Before(expires) {
				return nil, store.ErrDenied
			}
		}
		// The locked task serializes the receipt lookup and write. Reauthorize
		// even a replay, but return the prior response before checking revision.
		scopeKey := []string{i.Actor, op, id}
		if op == "openActionSession" {
			scopeKey = append(scopeKey, i.Ref())
		}
		source, _ := registry.Digest(scopeKey)
		digest, err := registry.Digest([]any{cmd, card})
		if err != nil {
			return nil, kernel.ErrInput
		}
		var prior string
		var response json.RawMessage
		err = tx.QueryRow(ctx, "SELECT digest,disposition FROM wf.inbox WHERE tenant=$1 AND ns=$2 AND source=$3 AND id=$4", i.Tenant, i.Namespace, source, key).Scan(&prior, &response)
		if err == nil {
			if prior != digest {
				return nil, store.ErrReused
			}
			// Encode replay receipts in the same key order as first delivery.
			var receipt map[string]json.RawMessage
			if err = json.Unmarshal(response, &receipt); err != nil {
				return nil, err
			}
			return receipt, nil
		}
		if err != pgx.ErrNoRows {
			return nil, err
		}
		if card != "" && (cmd.Revision != boundRevision || cmd.Action != boundAction) {
			return nil, store.ErrDenied
		}
		if paused || cmd.Revision != h.Revision || h.Status == "DECIDED" || (op != "claimHumanTask" && cmd.EvidenceDigest != h.Digest) {
			return nil, kernel.ErrConflict
		}
		if !slices.Contains(h.Actions, cmd.Action) {
			return nil, store.ErrDenied
		}
		now := db.Clock()
		if !now.Before(q.until) {
			return nil, store.ErrDenied
		}
		err = nil // A receipt miss starts a new command.
		var result store.Object
		switch op {
		case "openActionSession":
			token := db.ID()
			expiry := now.Add(2 * time.Minute)
			if q.until.Before(expiry) {
				expiry = q.until
			}
			_, err = tx.Exec(ctx, "INSERT INTO wf.action_session VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)", i.Tenant, i.Namespace, token, i.Ref(), id, h.Revision, cmd.Action, h.Digest, expiry, policyDigest)
			result = store.Object{"sessionId": token, "expiresAt": expiry}
		case "claimHumanTask", "decide":
			status, owner := "CLAIMED", i.Actor
			if op == "decide" {
				if h.Status != "CLAIMED" || len(cmd.Fields) != 0 || (cmd.Action != "approve" && cmd.Comment == "") {
					return nil, store.ErrDenied
				}
				status, owner = "DECIDED", h.owner
				_, err = tx.Exec(ctx, `INSERT INTO wf.decision VALUES($1,$2,$3,$4,$5,$6,$7,NULLIF($8,''),$9,$10,$11,NULLIF($12,''),$13,$14,$15,$16,NULLIF($17::bigint,0),NULLIF($18::bigint,0))`,
					i.Tenant, i.Namespace, db.ID(), id, h.Revision, i.Actor, q.represented, q.delegation, h.Digest, cmd.Action, i.Revision(), q.mandate, cmd.Comment, now, i.Ref(), cmd.Fields, q.mandateRevision, q.delegationRevision)
				if err != nil {
					return nil, err
				}
			}
			tag, e := tx.Exec(ctx, `UPDATE wf.human_task SET status=$4,assignee=$5,revision=revision+1 WHERE tenant=$1 AND ns=$2 AND id=$3 AND revision=$6`, i.Tenant, i.Namespace, id, status, owner, h.Revision)
			if e != nil {
				return nil, e
			}
			if tag.RowsAffected() != 1 {
				return nil, kernel.ErrConflict
			}
			if op == "decide" && h.evidence.Release != "" {
				if err = db.Reply(ctx, tx, i.Principal, h.evidence.Run, h.evidence.Visit, h.evidence.Release, cmd.Action, store.Object{"action": cmd.Action}); err != nil {
					return nil, err
				}
			}
			// Another part may act on the decision, in this transaction.
			if op == "decide" {
				if err = db.Decided(ctx, tx, i.Principal, h.evidence.CaseID, h.evidence.Kind, cmd.Action, i.Actor); err != nil {
					return nil, err
				}
			}
			result = store.Object{"id": id, "status": status, "revision": h.Revision + 1}
		default:
			return nil, store.ErrDenied
		}
		if err != nil {
			return nil, err
		}
		_, err = tx.Exec(ctx, "INSERT INTO wf.inbox(tenant,ns,source,id,digest,disposition) VALUES($1,$2,$3,$4,$5,$6)", i.Tenant, i.Namespace, source, key, digest, result)
		return result, err
	})
}

// tasks serves human nodes: it opens a task for the node and sends the
// reminder and the escalation.
type tasks struct{}

func (tasks) Open(w *store.Wait) error {
	s, v, n := w.State, w.Visit, w.Node
	id, _ := s.Input["caseId"].(string)
	rev, _ := s.Input["revision"].(float64)
	var current int64
	var unit string
	err := w.Tx.QueryRow(w.Ctx, `SELECT c.revision,m.unit FROM wf.case_record c JOIN wf.member m ON
 (c.tenant,c.ns,c.owner_id)=(m.tenant,m.ns,m.actor) WHERE c.tenant=$1 AND c.ns=$2 AND c.id=$3 AND c.status='ACTIVE' AND m.active FOR SHARE`, w.Principal.Tenant, w.Principal.Namespace, id).Scan(&current, &unit)
	if err == pgx.ErrNoRows || err == nil && float64(current) != rev {
		w.Block("MISSING_EVIDENCE")
		return nil
	}
	if err != nil {
		return err
	}
	a := Assignment{Run: w.Run, Visit: v.ID, CaseID: id, Kind: w.DB.Pack.AssignmentKind(n.Assign), Unit: unit, Actions: slices.Sorted(maps.Keys(n.Edges)), Release: s.Digest}
	// Bind policy results and receipt references to the same review
	// digest as the current document. Never project worker payloads.
	a.Context = store.Object{}
	for node, out := range s.Outputs {
		if !w.Plan.Visible(v.Node, node) {
			continue
		}
		switch w.Plan.Step(node).Kind {
		case "decision", "wait":
			a.Context[node] = out
		}
	}
	policy := w.DB.Pack.HumanPolicy()
	if policy == nil {
		w.Block("INVALID_SCHEMA")
		return nil
	}
	a.Amount, a.Currency = policy.Terms(v.Input)
	reminder, escalate := policy.Schedule()
	if reminder <= 0 || escalate <= reminder {
		w.Block("INVALID_SCHEMA")
		return nil
	}
	if !w.DB.Pack.ValidAssignment(a.Kind, a.Amount, a.Currency) {
		w.Block("INVALID_SCHEMA")
		return nil
	}
	task := w.DB.ID()
	missing, err := openHuman(w.Ctx, w.DB, w.Tx, w.Principal, task, a)
	if errors.Is(err, store.ErrEvidence) {
		w.Block("MISSING_EVIDENCE")
		return nil
	}
	if err != nil {
		return err
	}
	if missing {
		w.Block("MISSING_MANAGER")
		return nil
	}
	w.Event("HUMAN_OPENED", store.Object{"taskId": task, "visit": v.ID})
	if err = w.SetTimer("reminder", reminder); err != nil {
		return err
	}
	return w.SetTimer("escalate", escalate)
}

func (tasks) Timer(w *store.Wait, kind string) error {
	t, ns := w.Principal.Tenant, w.Principal.Namespace
	var id string
	err := w.Tx.QueryRow(w.Ctx, "SELECT id FROM wf.human_task WHERE tenant=$1 AND ns=$2 AND run_id=$3 AND visit_id=$4 FOR UPDATE", t, ns, w.Run, w.Visit.ID).Scan(&id)
	if err != nil {
		return err
	}
	h, err := loadHuman(w.Ctx, w.Tx, w.DB.Member(w.Principal, false), id, true)
	if err != nil && err != kernel.ErrConflict && err != store.ErrEvidence && err != pgx.ErrNoRows {
		return err
	}
	eligible := err == nil && w.DB.Pack.HasReaders(h.evidence.Kind) && (h.Status == "CLAIMED" || h.Status == "PENDING")
	if kind == "escalate" && eligible {
		eligible = false
		if h.evidence.Kind == "manager" {
			var boss, role string
			err = w.Tx.QueryRow(w.Ctx, `SELECT b.actor,b.role FROM wf.member m JOIN wf.member b
 ON (b.tenant,b.ns,b.actor)=(m.tenant,m.ns,m.manager)
 WHERE m.tenant=$1 AND m.ns=$2 AND m.actor=$3 AND m.active AND b.active FOR SHARE`, t, ns, h.owner).Scan(&boss, &role)
			if err != nil && err != pgx.ErrNoRows {
				return err
			}
			if boss != "" && boss != h.owner {
				h.owner = boss
				h.escalated = true
				i := w.DB.Member(store.Principal{Tenant: t, Namespace: ns, Actor: boss, Role: role}, true)
				_, err = qualify(w.Ctx, w.DB, w.Tx, i, h)
				if err != nil && err != store.ErrDenied && err != kernel.ErrConflict && err != pgx.ErrNoRows {
					return err
				}
				eligible = err == nil
			}
		}
		if eligible {
			_, err = w.Tx.Exec(w.Ctx, "UPDATE wf.human_task SET assignee=$4,escalated=true,revision=revision+1 WHERE tenant=$1 AND ns=$2 AND id=$3", t, ns, id, h.owner)
			if err != nil {
				return err
			}
		}
	}
	if !eligible {
		_, err = w.Tx.Exec(w.Ctx, "UPDATE wf.human_task SET status='INCIDENT',revision=revision+1 WHERE tenant=$1 AND ns=$2 AND id=$3", t, ns, id)
		w.Block("ASSIGNMENT_BLOCKED")
		return err
	}
	event := w.DB.ID()
	body := store.Object{"id": event, "taskId": id, "namespace": ns, "kind": kind}
	w.Event("HUMAN_NOTIFICATION", body)
	_, err = w.Tx.Exec(w.Ctx, "INSERT INTO wf.outbox(tenant,ns,id,subject,envelope) VALUES($1,$2,$3,$4,$5)", t, ns, event, "notify.v1."+t+".human", body)
	return err
}
