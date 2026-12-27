package store

import (
	"context"
	"errors"
	"example.com/tessora/internal/domainpack"

	"github.com/jackc/pgx/v5"

	"example.com/tessora/internal/kernel"
)

var ErrBudget = errors.New("BUDGET_EXHAUSTED")

// Lock the namespace
// before the case on both paths. No counters change on a failed admission.
func reserveUsage(ctx context.Context, tx pgx.Tx, p Principal, root, call string, maximum int64, m domainpack.Meter) error {
	if !m.Valid() {
		return kernel.ErrInput
	}
	if maximum <= 0 || maximum > 10000 || root == "" || call == "" {
		return kernel.ErrInput
	}
	ids := []string{"namespace", "case:" + root}
	for i, id := range ids {
		limit := int64(10000)
		if i == 0 {
			limit = 100000
		}
		_, err := tx.Exec(ctx, `INSERT INTO wf.budgets(tenant,ns,id,token_limit,micro_limit) VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`, p.Tenant, p.Namespace, id, limit, m.Price*limit)
		if err != nil {
			return err
		}
		var fits bool
		err = tx.QueryRow(ctx, `SELECT token_limit-held-spent >= $4 AND micro_limit-micro_held-micro_spent >= $5 FROM wf.budgets WHERE tenant=$1 AND ns=$2 AND id=$3 FOR UPDATE`, p.Tenant, p.Namespace, id, maximum, m.Price*maximum).Scan(&fits)
		if err != nil {
			return err
		}
		if i == 0 {
			var existing string
			var amount int64
			var rate string
			err = tx.QueryRow(ctx, "SELECT budget_id,amount,rate_version FROM wf.reservations WHERE tenant=$1 AND ns=$2 AND provider_call_id=$3 AND budget_id<>'namespace'", p.Tenant, p.Namespace, call).Scan(&existing, &amount, &rate)
			if err == nil {
				if rate != m.RateID() || existing != ids[1] || amount != maximum {
					return kernel.ErrConflict
				}
				return nil
			}
			if err != pgx.ErrNoRows {
				return err
			}
		}
		if !fits {
			return ErrBudget
		}
	}
	for _, id := range ids {
		_, err := tx.Exec(ctx, "INSERT INTO wf.reservations VALUES($1,$2,$3,$4,$5,'tokens',$6,'HELD')", p.Tenant, p.Namespace, id, call, maximum, m.RateID())
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "UPDATE wf.budgets SET held=held+$4,micro_held=micro_held+$5 WHERE tenant=$1 AND ns=$2 AND id=$3", p.Tenant, p.Namespace, id, maximum, m.Price*maximum)
		if err != nil {
			return err
		}
	}
	return nil
}

func settleUsage(ctx context.Context, tx pgx.Tx, p Principal, call, charge string, actual int64, m domainpack.Meter) error {
	if !m.Valid() {
		return kernel.ErrInput
	}
	if actual < 0 || charge == "" {
		return kernel.ErrInput
	}
	rows, err := tx.Query(ctx, `SELECT b.id,r.amount,r.state FROM wf.budgets b JOIN wf.reservations r ON
 (b.tenant,b.ns,b.id)=(r.tenant,r.ns,r.budget_id)
 WHERE r.tenant=$1 AND r.ns=$2 AND r.provider_call_id=$3 AND r.rate_version=$4 ORDER BY b.id='namespace' DESC FOR UPDATE`, p.Tenant, p.Namespace, call, m.RateID())
	if err != nil {
		return err
	}
	type hold struct {
		ID     string
		Amount int64
		State  string
	}
	holds, err := pgx.CollectRows(rows, pgx.RowToStructByPos[hold])
	if err != nil {
		return err
	}
	if len(holds) != 2 || actual > holds[0].Amount {
		return kernel.ErrConflict
	}
	tag, err := tx.Exec(ctx, `INSERT INTO wf.usage VALUES($1,$2,$7,$3,$4,$5,'tokens',$8,$6,false) ON CONFLICT DO NOTHING`, p.Tenant, p.Namespace, charge, call, actual, actual*m.Price, m.Provider, m.RateID())
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		var ok bool
		err = tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM wf.usage WHERE tenant=$1 AND ns=$2 AND charge_id=$3 AND call_id=$4 AND quantity=$5 AND provider=$6 AND rate_version=$7 AND cost_micro_usd=$8)", p.Tenant, p.Namespace, charge, call, actual, m.Provider, m.RateID(), actual*m.Price).Scan(&ok)
		if err != nil {
			return err
		}
		if !ok {
			return kernel.ErrConflict
		}
		return nil
	}
	for _, h := range holds {
		if h.State != "HELD" || h.Amount != holds[0].Amount {
			return kernel.ErrConflict
		}
		_, err = tx.Exec(ctx, `UPDATE wf.budgets SET held=held-$4,spent=spent+$5,micro_held=micro_held-$6,micro_spent=micro_spent+$7 WHERE tenant=$1 AND ns=$2 AND id=$3`, p.Tenant, p.Namespace, h.ID, h.Amount, actual, h.Amount*m.Price, actual*m.Price)
		if err != nil {
			return err
		}
	}
	_, err = tx.Exec(ctx, "UPDATE wf.reservations SET state='SETTLED' WHERE tenant=$1 AND ns=$2 AND provider_call_id=$3", p.Tenant, p.Namespace, call)
	return err
}
