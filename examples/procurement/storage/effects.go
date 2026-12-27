package storage

import (
	"context"
	"errors"
	"example.com/tessora/internal/store"
	"time"

	"github.com/jackc/pgx/v5"

	"example.com/tessora/examples/procurement"
	"example.com/tessora/examples/procurement/decision"
	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/registry"
)

func (w *purchaseTx) receive() error {
	e := &w.purchase.Evidence
	source, correlation, ok := w.Pack().SignalBinding()
	if !ok || !w.Pack().Extensions().Has("procurement.purchase") || !w.Pack().Extensions().Has("procurement.shipment") || correlation != procurement.Correlation {
		return store.ErrEvidence
	}
	key, err := w.Correlate(w.ctx, w.tx, source, correlation, w.id, e.Document.Version, e.PO)
	if err != nil {
		return err
	}
	rows, err := w.tx.Query(w.ctx, `SELECT message_id,payload_ref FROM wf.signals WHERE tenant=$1 AND ns=$2 AND source=$5 AND correlation=$3 AND consumed_by IS NULL AND expires_at>$4 FOR UPDATE`, w.p.Tenant, w.p.Namespace, key, w.Now(), source)
	if err != nil {
		return err
	}
	type fact struct{ ID, Receipt string }
	shipment, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[fact])
	if err == pgx.ErrNoRows || err == pgx.ErrTooManyRows {
		return store.ErrEvidence
	}
	if err != nil {
		return err
	}
	_, err = w.tx.Exec(w.ctx, "UPDATE wf.signals SET consumed_by=$4 WHERE tenant=$1 AND ns=$2 AND source=$5 AND message_id=$3", w.p.Tenant, w.p.Namespace, shipment.ID, w.ID(), source)
	e.Shipment = shipment.Receipt
	w.State = "DELIVERED"
	return err
}

func (w *purchaseTx) intent(kind string) procurement.Intent {
	e := w.purchase.Evidence
	revision := e.AwardRevision
	if kind == "pay" {
		revision = w.PaymentRevision
	}
	key, _ := registry.Digest([]any{w.p.Tenant, w.p.Namespace, w.id, kind, e.Installment, revision})
	return procurement.Intent{Key: key, Kind: kind, Digest: w.digest(), Vendor: e.Vendor, Amount: e.Amount, Currency: e.Currency, Destination: e.Destination, Invoice: e.Invoice, PO: e.PO, Item: e.Item, Quantity: e.Quantity}
}

// Match both the immutable order and the fixture invoice. The fixture
// permits only full delivery, one invoice and one payment per case.
func (w *purchaseTx) match() error {
	e := &w.purchase.Evidence
	if e.Shipment == "" || w.ITAccepted == "" || w.RequesterAccepted != e.Owner || w.ITAccepted == e.Owner {
		return store.ErrEvidence
	}
	order := w.intent("order")
	order.Digest = w.Award.Digest
	order.PO = ""
	order.Invoice = ""
	invoice, err := w.ERP.Invoice(order)
	if err != nil || !e.Matches(invoice) {
		return store.ErrEvidence
	}
	e.Invoice = invoice.ID
	return nil
}

func (w *purchaseTx) verify(kind string) error {
	if w.Budget != "HELD" {
		return kernel.ErrConflict
	}
	if kind == "cancel" {
		if w.purchase.Evidence.PO == "" || w.Receipt != "" {
			return kernel.ErrConflict
		}
		return nil
	}
	if err := w.baseline(false); err != nil {
		return err
	}
	policy, err := decision.Lock(decision.Award)
	if err != nil || policy != w.purchase.Evidence.Policy {
		return store.ErrDenied
	}
	a, err := w.authority(w.Award.Actor, w.purchase.Evidence.Role, "award")
	if err != nil {
		return err
	}
	original := w.purchase.Evidence
	original.Invoice = ""
	original.Shipment = ""
	original.PO = ""
	a.Digest, err = registry.Digest(original)
	if err != nil || a != w.Award {
		return store.ErrDenied
	}
	switch kind {
	case "order":
		if w.purchase.Evidence.PO != "" || w.digest() != w.Award.Digest {
			return store.ErrDenied
		}
	case "pay":
		if err = w.match(); err != nil {
			return err
		}
		pay, err := w.authority(w.Payment.Actor, "finance", "pay")
		if err != nil || pay != w.Payment {
			return store.ErrDenied
		}
	default:
		return store.ErrDenied
	}
	return nil
}

func (w *purchaseTx) prepare(kind string) error {
	if err := w.verify(kind); err != nil {
		return err
	}
	in := w.intent(kind)
	if err := w.ERP.Prepare(in); err != nil {
		return err
	}
	task, err := w.newEffectTask(in)
	if err != nil {
		return err
	}
	_, err = w.tx.Exec(w.ctx, `INSERT INTO wf.effects(tenant,ns,operation_key,task_id,digest,state,provider,case_id,kind,intent,deadline)
 VALUES($1,$2,$3,$4,$5,'PREPARED','fixture',$6,$7,$8,$9)`, w.p.Tenant, w.p.Namespace, in.Key, task, in.Digest, w.id, kind, in, w.Now().Add(time.Hour))
	if err != nil {
		return err
	}
	w.Operation = in.Key
	w.State = "PREPARED"
	if kind == "cancel" {
		w.State = "COMPENSATING"
	}
	return nil
}

type effect struct {
	Intent     procurement.Intent
	State      string
	Deadline   time.Time
	Generation int64
}

func (w *purchaseTx) effect() (effect, error) {
	var e effect
	err := w.tx.QueryRow(w.ctx, `SELECT intent,state,deadline,generation FROM wf.effects WHERE tenant=$1 AND ns=$2 AND operation_key=$3 AND case_id=$4 AND provider='fixture' FOR UPDATE`, w.p.Tenant, w.p.Namespace, w.Operation, w.id).Scan(&e.Intent, &e.State, &e.Deadline, &e.Generation)
	if err == nil && e.Intent != w.intent(e.Intent.Kind) {
		return e, store.ErrEvidence
	}
	return e, err
}

func (w *purchaseTx) mark(state string) error {
	_, err := w.tx.Exec(w.ctx, "UPDATE wf.effects SET state=$4,reserved_at=$5 WHERE tenant=$1 AND ns=$2 AND operation_key=$3", w.p.Tenant, w.p.Namespace, w.Operation, state, w.Now())
	if err != nil {
		return err
	}
	return w.track(w.Operation, state, "")
}
func (w *purchaseTx) openIncident(kind, category string) error {
	w.Incident = w.ID()
	owner := "operator"
	if kind == "pay" {
		owner = "reconciler"
	}
	_, err := w.tx.Exec(w.ctx, `INSERT INTO wf.incident(tenant,ns,id,operation_key,category,owner,state,revision,opened_at) VALUES($1,$2,$3,$4,$5,$6,'OPEN',1,$7)`, w.p.Tenant, w.p.Namespace, w.Incident, w.Operation, category, owner, w.Now())
	if err != nil {
		return err
	}
	alert := w.ID()
	_, err = w.tx.Exec(w.ctx, "INSERT INTO wf.outbox(tenant,ns,id,subject,envelope) VALUES($1,$2,$3,$4,$5)", w.p.Tenant, w.p.Namespace, alert, "notify.v1."+w.p.Tenant+".human", store.Object{"id": alert, "kind": category, "incidentId": w.Incident, "namespace": w.p.Namespace})
	return err
}

// ProcessEffect reserves exactly one send. The uncertainty fence commits
// before provider I/O. No scanner selects an unknown operation for dispatch.
func (db session) ProcessEffect(ctx context.Context) error {
	p := db.Scope()
	if db.ERP == nil || p.Pool != "" || p.Role != "" {
		return store.ErrDenied
	}
	var id, key string
	var generation int64
	err := db.Scoped(ctx, func(tx pgx.Tx) error {
		id = ""
		key = ""
		err := tx.QueryRow(ctx, `SELECT e.case_id FROM wf.effects e JOIN wf.case_record c ON (c.tenant,c.ns,c.id)=(e.tenant,e.ns,e.case_id)
 WHERE e.tenant=$1 AND e.ns=$2 AND e.state='PREPARED' AND e.provider='fixture' ORDER BY e.deadline LIMIT 1 FOR UPDATE OF c SKIP LOCKED`, p.Tenant, p.Namespace).Scan(&id)
		if err == pgx.ErrNoRows {
			return db.alertAbandoned(ctx, tx, p)
		}
		if err != nil {
			return err
		}
		w, err := db.lockPurchase(ctx, tx, p, id)
		if err != nil {
			return err
		}
		e, err := w.effect()
		if err != nil {
			return err
		}
		if e.State != "PREPARED" {
			return nil
		}
		generation = e.Generation
		key = w.Operation
		w.State = "UNKNOWN_OUTCOME"
		if err = w.mark(w.State); err != nil {
			return err
		}
		return w.save("reserve", "", "single send reserved")
	})
	if err != nil || key == "" {
		return err
	}
	// Never repeat a provider write on serialization retry. A crashed sender
	// leaves an unknown operation, recoverable only by an authorized lookup.
	sent := false
	return db.Scoped(ctx, func(tx pgx.Tx) error {
		w, err := db.lockPurchase(ctx, tx, p, id)
		if err != nil {
			return err
		}
		if sent || w.Operation != key || w.State != "UNKNOWN_OUTCOME" || w.Incident != "" {
			return nil
		}
		e, err := w.effect()
		if err != nil {
			return err
		}
		if e.Generation != generation || e.State != "UNKNOWN_OUTCOME" {
			return nil
		}
		kind := e.Intent.Kind
		var receipt string
		if !w.Now().Before(e.Deadline) {
			err = store.ErrDenied
		} else {
			err = w.verify(kind)
		}
		if err != nil {
			if !errors.Is(err, store.ErrDenied) && !errors.Is(err, store.ErrEvidence) && !errors.Is(err, kernel.ErrConflict) {
				return err
			}
			w.State = "INCIDENT"
			if err = w.mark("NOT_SENT"); err != nil {
				return err
			}
			err = w.openIncident(kind, "POLICY_OR_DEADLINE")
		} else {
			sent = true
			receipt, err = db.ERP.Submit(e.Intent)
			switch err {
			case nil:
				err = w.confirm(kind, receipt)
			case procurement.Refused:
				w.State = "INCIDENT"
				if err = w.mark("REFUSED"); err != nil {
					return err
				}
				err = w.openIncident(kind, "PROVIDER_REFUSED")
			default:
				err = w.openIncident(kind, "UNKNOWN_OUTCOME")
			}
		}
		if err != nil {
			return err
		}
		return w.save(kind, "", w.State)
	})
}

func (w *purchaseTx) confirm(kind, receipt string) error {
	if receipt == "" {
		return store.ErrEvidence
	}
	t, n := w.p.Tenant, w.p.Namespace
	tag, err := w.tx.Exec(w.ctx, `UPDATE wf.effects SET state='CONFIRMED',receipt_id=$4 WHERE tenant=$1 AND ns=$2 AND operation_key=$3 AND state='UNKNOWN_OUTCOME' AND receipt_id IS NULL`, t, n, w.Operation, receipt)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return kernel.ErrConflict
	}
	if err = w.track(w.Operation, "CONFIRMED", receipt); err != nil {
		return err
	}
	switch kind {
	case "order":
		w.purchase.Evidence.PO = receipt
		w.State = "ORDERED"
	case "pay":
		w.Receipt = receipt
		w.State = "PAID"
		w.Budget = "SETTLED"
	case "cancel":
		// The budget is local. Record the distinct reverse dependency and
		// release atomically, only after authoritative cancellation.
		release := w.intent("release")
		task, err := w.newEffectTask(release)
		if err != nil {
			return err
		}
		_, err = w.tx.Exec(w.ctx, `INSERT INTO wf.effects(tenant,ns,operation_key,task_id,digest,state,provider,case_id,kind,intent,deadline)
 VALUES($1,$2,$3,$4,$5,'CONFIRMED','budget',$6,'release',$7,$8)`, t, n, release.Key, task, release.Digest, w.id, release, w.Now().Add(time.Hour))
		if err != nil {
			return err
		}
		if err = w.track(release.Key, "CONFIRMED", ""); err != nil {
			return err
		}
		w.State = "CANCELLED"
		w.Budget = "RELEASED"
	default:
		return store.ErrDenied
	}
	if kind != "order" {
		_, err = w.tx.Exec(w.ctx, "UPDATE wf.case_record SET status='CLOSED',closed_at=$4 WHERE tenant=$1 AND ns=$2 AND id=$3", t, n, w.id, w.Now())
	}
	return err
}

func (w *purchaseTx) resolve(i store.Subject, reason string) error {
	if w.State != "UNKNOWN_OUTCOME" && w.State != "INCIDENT" {
		return kernel.ErrConflict
	}
	e, err := w.effect()
	if err != nil {
		return err
	}
	kind := e.Intent.Kind
	if i.Actor == w.owner || i.Actor == w.purchase.Evidence.Buyer || i.Actor == w.Award.Actor || i.Actor == w.Payment.Actor ||
		(kind == "pay" && i.Role != "reconciler") || (kind != "pay" && i.Role != "operator") {
		return store.ErrDenied
	}
	if w.Incident == "" {
		if err = w.openIncident(kind, "UNKNOWN_OUTCOME"); err != nil {
			return err
		}
	}
	switch e.State {
	case "UNKNOWN_OUTCOME":
		receipt, err := w.ERP.Lookup(e.Intent)
		if err != nil {
			return nil
		} // retain the incident, never infer non-execution
		if err = w.confirm(kind, receipt); err != nil {
			return err
		}
	case "REFUSED", "NOT_SENT":
		if err = w.Admit(w.ctx, w.tx); err != nil {
			return err
		}
		if err = w.verify(kind); err != nil {
			return err
		}
		_, err = w.tx.Exec(w.ctx, "UPDATE wf.effects SET state='PREPARED',generation=generation+1,deadline=$4 WHERE tenant=$1 AND ns=$2 AND operation_key=$3", i.Tenant, i.Namespace, w.Operation, w.Now().Add(time.Hour))
		if err != nil {
			return err
		}
		if err = w.track(w.Operation, "PREPARED", ""); err != nil {
			return err
		}
		w.State = "PREPARED"
		if kind == "cancel" {
			w.State = "COMPENSATING"
		}
	default:
		return kernel.ErrConflict
	}
	tag, err := w.tx.Exec(w.ctx, `UPDATE wf.incident SET state='RESOLVED',resolver=$4,reason=$5,resolved_at=$6,revision=revision+1 WHERE tenant=$1 AND ns=$2 AND id=$3 AND owner=$7 AND state='OPEN'`, i.Tenant, i.Namespace, w.Incident, i.Actor, reason, w.Now(), i.Role)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return kernel.ErrConflict
	}
	w.Incident = ""
	return nil
}

// A sender may die between the durable reservation and recording the
// provider response. Report the orphan without issuing another submission.
func (db session) alertAbandoned(ctx context.Context, tx pgx.Tx, p store.Principal) error {
	var id string
	err := tx.QueryRow(ctx, `SELECT c.id FROM wf.effects e JOIN wf.case_record c
 ON (c.tenant,c.ns,c.id)=(e.tenant,e.ns,e.case_id)
 WHERE e.tenant=$1 AND e.ns=$2 AND e.state='UNKNOWN_OUTCOME' AND e.reserved_at<=$3
 AND NOT EXISTS(SELECT 1 FROM wf.incident i WHERE (i.tenant,i.ns,i.operation_key)=(e.tenant,e.ns,e.operation_key) AND i.state='OPEN')
 ORDER BY e.reserved_at LIMIT 1 FOR UPDATE OF c SKIP LOCKED`, p.Tenant, p.Namespace, db.Now().Add(-time.Minute)).Scan(&id)
	if err == pgx.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	w, err := db.lockPurchase(ctx, tx, p, id)
	if err != nil {
		return err
	}
	if w.Incident != "" || w.State != "UNKNOWN_OUTCOME" {
		return nil
	}
	e, err := w.effect()
	if err != nil {
		return err
	}
	if err = w.openIncident(e.Intent.Kind, "UNKNOWN_OUTCOME"); err != nil {
		return err
	}
	return w.save("recovery", "", "unresolved send")
}
