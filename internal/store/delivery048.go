package store

import (
	"context"
	"github.com/jackc/pgx/v5"
)

// CheckDelivery rejects a resumed dispatcher whose outbox lease expired
// while waiting for a distributed grant. PubAck loss still uses the same ID.
func (db Store) CheckDelivery(ctx context.Context, p Principal, d Delivery) error {
	return db.scoped(ctx, p, func(tx pgx.Tx) error {
		var live bool
		err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM wf.outbox WHERE tenant=$1 AND ns=$2 AND id=$3 AND owner_id=$4 AND published_at IS NULL AND lease_until>clock_timestamp())`, p.Tenant, p.Namespace, d.ID, d.Owner).Scan(&live)
		if err == nil && !live {
			return ErrStale
		}
		return err
	})
}
