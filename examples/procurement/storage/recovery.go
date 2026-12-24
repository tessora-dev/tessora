package storage

import (
	"context"
	"example.com/tessora/examples/procurement"
	"example.com/tessora/internal/store"
	"github.com/jackc/pgx/v5"
)

func (db session) Quarantine(ctx context.Context, tx pgx.Tx) error {
	p := db.Scope()
	rows, err := tx.Query(ctx, `SELECT case_id,operation_key FROM wf.effects WHERE tenant=$1 AND ns=$2 AND state IN ('PREPARED','UNKNOWN_OUTCOME') ORDER BY case_id`, p.Tenant, p.Namespace)
	if err != nil {
		return err
	}
	type pending struct{ Case, Operation string }
	items, err := pgx.CollectRows(rows, pgx.RowToStructByPos[pending])
	if err != nil {
		return err
	}
	for _, item := range items {
		w, err := db.lockPurchase(ctx, tx, p, item.Case)
		if err != nil {
			return err
		}
		if w.Operation != item.Operation {
			return store.ErrEvidence
		}
		e, err := w.effect()
		if err != nil {
			return err
		}
		if e.State != "PREPARED" && e.State != "UNKNOWN_OUTCOME" {
			return store.ErrEvidence
		}
		if w.Incident != "" && e.State == "UNKNOWN_OUTCOME" {
			continue
		}
		w.State = "UNKNOWN_OUTCOME"
		if err = w.mark(w.State); err != nil {
			return err
		}
		if err = w.openIncident(e.Intent.Kind, "RESTORE_UNCERTAIN"); err != nil {
			return err
		}
		if err = w.save("restore", "", "provider lookup required"); err != nil {
			return err
		}
	}
	return nil
}
func (db session) VerifyLedger(ctx context.Context, tx pgx.Tx) error {
	p := db.Scope()
	rows, err := tx.Query(ctx, `SELECT intent,coalesce(receipt_id,''),state,operation_key,digest FROM wf.effects WHERE tenant=$1 AND ns=$2 AND provider='fixture'`, p.Tenant, p.Namespace)
	if err != nil {
		return err
	}
	defer rows.Close()
	expected := map[procurement.Intent]string{}
	for rows.Next() {
		var in procurement.Intent
		var receipt, state, key, digest string
		if err = rows.Scan(&in, &receipt, &state, &key, &digest); err != nil {
			return err
		}
		if state != "CONFIRMED" || receipt == "" || in.Key != key || in.Digest != digest {
			return store.ErrEvidence
		}
		expected[in] = receipt
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if db.ERP.CheckInventory(expected) != nil {
		return store.ErrEvidence
	}
	return nil
}
