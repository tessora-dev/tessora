package store

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"example.com/tessora/examples"
	"example.com/tessora/internal/decision"
	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/registry"
)

type PurchaseCommand struct {
	Action, Vendor, Digest, Reason, SealedDigest string
	Revision                                     int64
}

// The local ERP supports one complete three-server shipment and installment.
// Submitted vendor IDs select immutable offers. No command supplies a price,
// beneficiary, destination, receipt or policy outcome.
type transactionEvidence struct {
	Agent                                                                *agentEvidence `json:",omitempty"`
	Case, Owner, Unit, Buyer, ManagerDecision, BuyerDecision             string
	Document                                                             DocumentRef
	AwardRevision                                                        int64
	Vendor, Amount, Currency, Destination, Item, Policy, Role, Rationale string
	Quantity                                                             int
	PO, Shipment, Invoice, Installment                                   string
}
type approval struct {
	Actor, Digest, Mandate string
	Revision, Policy       int64
}
type purchase struct {
	PaymentRevision                             int64
	Revision                                    int64
	State, Budget, Operation, Incident, Receipt string
	Evidence                                    transactionEvidence
	Award, Payment                              approval
	RequesterAccepted, ITAccepted               string
}

type purchaseTx struct {
	Store
	ctx                        context.Context
	tx                         pgx.Tx
	p                          Principal
	id, owner, unit, caseState string
	head                       int64
	purchase
}

func (db Store) lockPurchase(ctx context.Context, tx pgx.Tx, p Principal, id string) (*purchaseTx, error) {
	w := &purchaseTx{Store: db, ctx: ctx, tx: tx, p: p, id: id}
	err := tx.QueryRow(ctx, `SELECT c.owner_id,c.revision,m.unit,c.status FROM wf.case_record c JOIN wf.member m
 ON (m.tenant,m.ns,m.actor)=(c.tenant,c.ns,c.owner_id)
 WHERE c.tenant=$1 AND c.ns=$2 AND c.id=$3 FOR UPDATE OF c FOR SHARE OF m`, p.Tenant, p.Namespace, id).Scan(&w.owner, &w.head, &w.unit, &w.caseState)
	if err != nil {
		return nil, err
	}
	err = tx.QueryRow(ctx, "SELECT snapshot FROM wf.purchase WHERE tenant=$1 AND ns=$2 AND case_id=$3", p.Tenant, p.Namespace, id).Scan(&w.purchase)
	if err == pgx.ErrNoRows {
		w.Revision = w.head
		w.State = "DRAFT"
		w.Budget = "NONE"
		return w, nil
	}
	return w, err
}

func (w *purchaseTx) digest() string {
	d, _ := registry.Digest(w.purchase.Evidence)
	return d
}
func (w *purchaseTx) view(role string) Object {
	e := w.purchase.Evidence
	if role != "finance" && role != "reconciler" {
		e.Destination = ""
	}
	out := Object{"revision": w.Revision, "state": w.State, "budget": w.Budget, "digest": w.digest(), "evidence": e}
	if w.Agents && role == "buyer" {
		var projection, report Object
		err := w.tx.QueryRow(w.ctx, `SELECT a.projection,CASE WHEN m.actor IS NOT NULL THEN b.body END
 FROM wf.agent_turn a LEFT JOIN wf.assessment m ON (a.tenant,a.ns,a.id)=(m.tenant,m.ns,m.turn_id)
 LEFT JOIN wf.agent_report b ON (a.tenant,a.ns,a.id)=(b.tenant,b.ns,b.turn_id)
 WHERE a.tenant=$1 AND a.ns=$2 AND a.case_id=$3 AND a.version=$4 AND a.assigned_buyer=$5 AND a.capability=$6`, w.p.Tenant, w.p.Namespace, w.id, w.head, w.p.Actor, compare).Scan(&projection, &report)
		if err == nil {
			out["sealed"] = projection
			out["sealedDigest"], _ = registry.Digest(projection)
			if report != nil {
				out["report"] = report
			}
		}
	}
	if e.PO != "" {
		out["poId"] = e.PO
	}
	if w.Incident != "" {
		out["incidentId"] = w.Incident
	}
	if w.Receipt != "" {
		out["receipt"] = w.Receipt
	}
	return out
}
func (w *purchaseTx) save(action, ref, reason string) error {
	w.Revision++
	t, n := w.p.Tenant, w.p.Namespace
	_, err := w.tx.Exec(w.ctx, `INSERT INTO wf.purchase VALUES($1,$2,$3,$4,$5) ON CONFLICT(tenant,ns,case_id)
 DO UPDATE SET revision=excluded.revision,snapshot=excluded.snapshot`, t, n, w.id, w.Revision, w.purchase)
	if err != nil {
		return err
	}
	_, err = w.tx.Exec(w.ctx, `INSERT INTO wf.purchase_event VALUES($1,$2,$3,$4,$5,$6,$7,NULLIF($8,''),$9,$10,$11,$12)`, t, n, w.id, w.Revision, w.ID(), action, w.p.Actor, ref, reason, w.digest(), w.purchase, w.now())
	return err
}

func (w *purchaseTx) visible(i identity) bool {
	if i.Actor == w.owner {
		return true
	}
	switch i.Role {
	case "buyer":
		return w.State == "DRAFT" || w.purchase.Evidence.Buyer == i.Actor
	case "executive", "head", "finance", "operator", "reconciler", "it":
		var unit string
		return w.tx.QueryRow(w.ctx, "SELECT unit FROM wf.member WHERE tenant=$1 AND ns=$2 AND actor=$3", i.Tenant, i.Namespace, i.Actor).Scan(&unit) == nil && unit == w.unit
	}
	return false
}

func (db Store) Purchase(ctx context.Context, scope Principal, c Credentials, op, id, key string, cmd PurchaseCommand) (any, error) {
	if db.ERP == nil {
		return nil, ErrHidden
	}
	return db.access(ctx, scope, c, op, id, func(tx pgx.Tx, i identity) (any, error) {
		if op != "getPurchase" && cmd.Action != "resolve" {
			if err := admit(ctx, tx, scope); err != nil {
				return nil, err
			}
		}
		w, err := db.lockPurchase(ctx, tx, i.Principal, id)
		if err != nil {
			return nil, err
		}
		if !w.visible(i) {
			return nil, ErrHidden
		}
		if op == "getPurchase" {
			return w.view(i.Role), nil
		}
		if op != "changePurchase" || key == "" || strings.TrimSpace(cmd.Reason) == "" || cmd.Action != "recommend" && cmd.Vendor != "" {
			return nil, kernel.ErrInput
		}
		source, _ := registry.Digest([]string{i.Actor, i.Role, op, id})
		digest, err := registry.Digest(cmd)
		if err != nil {
			return nil, kernel.ErrInput
		}
		var prior string
		var raw json.RawMessage
		err = tx.QueryRow(ctx, "SELECT digest,disposition FROM wf.inbox WHERE tenant=$1 AND ns=$2 AND source=$3 AND id=$4", i.Tenant, i.Namespace, source, key).Scan(&prior, &raw)
		if err == nil {
			if prior != digest {
				return nil, ErrReused
			}
			return raw, nil
		}
		if err != pgx.ErrNoRows {
			return nil, err
		}
		if cmd.Revision != w.Revision || (w.State != "DRAFT" && cmd.Digest != w.digest()) {
			return nil, kernel.ErrConflict
		}
		if w.caseState != "ACTIVE" {
			return nil, kernel.ErrConflict
		}
		if err = w.change(i, cmd); err != nil {
			return nil, err
		}
		if err = w.save(cmd.Action, i.ref, cmd.Reason); err != nil {
			return nil, err
		}
		out := w.view(i.Role)
		_, err = tx.Exec(ctx, "INSERT INTO wf.inbox(tenant,ns,source,id,digest,disposition) VALUES($1,$2,$3,$4,$5,$6)", i.Tenant, i.Namespace, source, key, digest, out)
		return out, err
	})
}

func (w *purchaseTx) change(i identity, c PurchaseCommand) error {
	e := &w.purchase.Evidence
	switch c.Action {
	case "inspect":
		return w.inspect(i, c.Reason, c.SealedDigest)
	case "recommend":
		if i.Role != "buyer" || i.Actor == w.owner {
			return ErrDenied
		}
		if w.State != "DRAFT" && w.State != "RECOMMENDED" && w.State != "AWARDED" {
			return kernel.ErrConflict
		}
		return w.recommend(i.Actor, c.Vendor, c.Reason)
	case "award":
		if w.State != "RECOMMENDED" {
			return kernel.ErrConflict
		}
		if err := w.baseline(false); err != nil {
			return err
		}
		a, err := w.authority(i.Actor, e.Role, "award")
		if err != nil {
			return err
		}
		w.Award = a
		w.State = "AWARDED"
	case "order":
		if i.Actor != e.Buyer || i.Role != "buyer" {
			return ErrDenied
		}
		if w.State != "AWARDED" {
			return kernel.ErrConflict
		}
		return w.prepare("order")
	case "withdraw":
		if i.Actor != w.owner {
			return ErrDenied
		}
		switch w.State {
		case "ORDERED", "DELIVERED", "MATCHED", "APPROVED":
			return w.prepare("cancel")
		case "PREPARED":
			// A queued write can still be withdrawn under the case lock.
			pending, err := w.effect()
			if err != nil {
				return err
			}
			if pending.State != "PREPARED" {
				return kernel.ErrConflict
			}
			if err = w.mark("CANCELLED"); err != nil {
				return err
			}
			if pending.Intent.Kind == "pay" {
				return w.prepare("cancel")
			}
			fallthrough
		case "RECOMMENDED", "AWARDED":
			w.State = "CANCELLED"
			w.Budget = "RELEASED"
			_, err := w.tx.Exec(w.ctx, "UPDATE wf.case_record SET status='CLOSED',closed_at=$4 WHERE tenant=$1 AND ns=$2 AND id=$3", i.Tenant, i.Namespace, w.id, w.now())
			return err
		default:
			return kernel.ErrConflict
		}
	case "receive":
		if i.Actor != w.owner {
			return ErrDenied
		}
		if w.State != "ORDERED" {
			return kernel.ErrConflict
		}
		return w.receive()
	case "accept":
		if w.State != "DELIVERED" {
			return kernel.ErrConflict
		}
		switch {
		case i.Actor == w.owner && w.RequesterAccepted == "":
			w.RequesterAccepted = i.Actor
		case i.Role == "it" && i.Actor != w.owner && i.Actor != e.Buyer && w.ITAccepted == "":
			w.ITAccepted = i.Actor
		default:
			return ErrDenied
		}
		if w.RequesterAccepted != "" && w.ITAccepted != "" {
			if err := w.match(); err != nil {
				return err
			}
			w.State = "MATCHED"
		}
	case "approve":
		if w.State != "MATCHED" {
			return kernel.ErrConflict
		}
		a, err := w.authority(i.Actor, "finance", "pay")
		if err != nil {
			return err
		}
		w.Payment = a
		w.PaymentRevision = w.Revision + 1
		w.State = "APPROVED"
	case "pay":
		if i.Actor != w.Payment.Actor || i.Role != "finance" {
			return ErrDenied
		}
		if w.State != "APPROVED" {
			return kernel.ErrConflict
		}
		return w.prepare("pay")
	case "resolve":
		return w.resolve(i, c.Reason)
	default:
		return kernel.ErrInput
	}
	return nil
}

func (w *purchaseTx) recommend(actor, vendor, reason string) error {
	var fixture struct {
		Currency, Estimate string
		Bids               []struct {
			Vendor    string `json:"vendor"`
			Amount    string `json:"amount"`
			Compliant bool   `json:"compliant"`
		}
	}
	raw, err := examples.Manifests.ReadFile("case.json")
	if err != nil {
		return err
	}
	if err = json.Unmarshal(raw, &fixture); err != nil {
		return err
	}
	e := transactionEvidence{Case: w.id, Owner: w.owner, Unit: w.unit, Buyer: actor, AwardRevision: w.Revision + 1, Vendor: vendor, Item: "server", Quantity: 3, Currency: fixture.Currency, Rationale: reason, Destination: "fixture-account-" + vendor, Installment: "1"}
	for _, bid := range fixture.Bids {
		if bid.Vendor == vendor && bid.Compliant {
			e.Amount = bid.Amount
		}
	}
	_, out, err := decision.Evaluate(decision.Award, Object{"amount": e.Amount, "currency": e.Currency})
	if err != nil {
		return kernel.ErrInput
	}
	e.Role = out["role"].(string)
	e.Policy, err = decision.Lock(decision.Award)
	if err != nil {
		return err
	}
	amount, err := strconv.ParseInt(e.Amount, 10, 64)
	if err != nil {
		return kernel.ErrInput
	}
	estimate, err := strconv.ParseInt(fixture.Estimate, 10, 64)
	if err != nil || amount > estimate {
		return ErrDenied
	}
	e.Document, err = document(w.ctx, w.tx, w.p, w.id, w.head)
	if err != nil {
		return err
	}
	w.purchase.Evidence = e
	w.purchase.Evidence.Agent, err = w.agentProof(fixture.Bids)
	if err != nil {
		return err
	}
	if err = w.baseline(true); err != nil {
		return err
	}
	w.State = "RECOMMENDED"
	w.Budget = "HELD"
	w.Award = approval{}
	return nil
}

// A graph cannot omit either prerequisite. Only reviews covering this
// document and sufficient value count. The buyer must own the review.
func (w *purchaseTx) baseline(first bool) error {
	e := &w.purchase.Evidence
	if !first {
		proof, err := w.agentProof(nil)
		if err != nil {
			return err
		}
		if proof != nil && (e.Agent == nil || *proof != *e.Agent) {
			return ErrEvidence
		}
	}
	if w.caseState != "ACTIVE" || e.Document.Version != w.head || e.Unit != w.unit || e.Owner != w.owner {
		return kernel.ErrConflict
	}
	ref, err := document(w.ctx, w.tx, w.p, w.id, w.head)
	if err != nil {
		return err
	}
	if ref != e.Document {
		return ErrEvidence
	}
	if _, err = w.read(w.ctx, artifact{version: ref.ObjectVersion, size: ref.Size, digest: ref.Digest}); err != nil {
		return err
	}
	for _, kind := range []string{"manager", "buyer"} {
		rows, err := w.tx.Query(w.ctx, `SELECT d.id FROM wf.decision d JOIN wf.human_task h
 ON (h.tenant,h.ns,h.id,h.digest)=(d.tenant,d.ns,d.task_id,d.digest)
 JOIN wf.member m ON (m.tenant,m.ns,m.actor)=(d.tenant,d.ns,d.actor)
 JOIN wf.member r ON (r.tenant,r.ns,r.actor)=(m.tenant,m.ns,$7)
 WHERE d.tenant=$1 AND d.ns=$2 AND h.evidence->>'Document'=$3 AND h.assignment_reason=$4
 AND d.action='approve' AND h.status='DECIDED' AND m.active AND r.active AND m.revision=d.policy_revision
 AND h.evidence->>'Currency'='TWD' AND (h.evidence->>'Amount')::bigint >= $5::text::bigint
 AND h.source_revision=r.revision AND h.evidence->>'Unit'=r.unit
 AND (($4='buyer' AND m.role='buyer' AND d.actor=$6 AND h.assignee=$6)
 OR ($4='manager' AND d.represented=r.manager AND d.actor=r.manager AND m.role='manager' AND d.actor<>$6 AND EXISTS(
 SELECT 1 FROM wf.authority a WHERE a.tenant=d.tenant AND a.ns=d.ns AND a.id=d.mandate_id AND a.principal=d.represented
 AND a.revision=d.mandate_revision AND a.start_at<=$8 AND a.end_at>$8 AND a.limit_minor>=$5::text::bigint AND a.action='approve' AND a.unit=r.unit AND a.currency='TWD' FOR SHARE)))
 AND NOT EXISTS(SELECT FROM wf.invalidation x WHERE (x.tenant,x.ns,x.decision_id)=(d.tenant,d.ns,d.id))
 FOR SHARE OF m,r,h`, w.p.Tenant, w.p.Namespace, ref.ID, kind, e.Amount, e.Buyer, e.Owner, w.now())
		if err != nil {
			return err
		}
		id, err := pgx.CollectExactlyOneRow(rows, pgx.RowTo[string])
		if err == pgx.ErrNoRows || err == pgx.ErrTooManyRows {
			return ErrDenied
		}
		if err != nil {
			return err
		}
		target := &e.ManagerDecision
		if kind == "buyer" {
			target = &e.BuyerDecision
		}
		if first {
			*target = id
		} else if *target != id {
			return ErrDenied
		}
	}
	return nil
}

func (w *purchaseTx) authority(actor, role, action string) (approval, error) {
	e := w.purchase.Evidence
	if actor == w.owner || actor == e.Buyer || actor == "" || action == "pay" && (actor == w.Award.Actor || actor == w.ITAccepted) {
		return approval{}, ErrDenied
	}
	rows, err := w.tx.Query(w.ctx, `SELECT m.revision,a.id,a.revision FROM wf.member m JOIN wf.authority a
 ON (a.tenant,a.ns,a.principal)=(m.tenant,m.ns,m.actor)
 WHERE m.tenant=$1 AND m.ns=$2 AND m.actor=$3 AND m.active AND m.role=$4 AND m.unit=$5
 AND a.action=$6 AND a.currency='TWD' AND a.unit=m.unit AND a.limit_minor>=$7::text::bigint AND a.start_at<=$8 AND $8<a.end_at FOR SHARE`, w.p.Tenant, w.p.Namespace, actor, role, e.Unit, action, e.Amount, w.now())
	if err != nil {
		return approval{}, err
	}
	type mandate struct {
		Member   int64
		ID       string
		Revision int64
	}
	m, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[mandate])
	if err == pgx.ErrNoRows || err == pgx.ErrTooManyRows {
		return approval{}, ErrDenied
	}
	return approval{actor, w.digest(), m.ID, m.Revision, m.Member}, err
}
