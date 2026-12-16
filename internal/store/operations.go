package store

import (
	"context"
	"example.com/tessora/internal/kernel"
	"github.com/jackc/pgx/v5"
)

func lockOps(ctx context.Context, tx pgx.Tx, p Principal, target string, exclusive bool) error {
	q := "SELECT pg_advisory_xact_lock_shared(hashtextextended($1,1))"
	if exclusive {
		q = "SELECT pg_advisory_xact_lock(hashtextextended($1,1))"
	}
	_, err := tx.Exec(ctx, q, p.Tenant+"/"+p.Namespace+"/"+target)
	return err
}
func admit(ctx context.Context, tx pgx.Tx, p Principal) error {
	if err := lockOps(ctx, tx, p, "restore", false); err != nil {
		return err
	}
	var fenced bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT FROM wf.recovery_fence WHERE tenant=$1 AND ns=$2)", p.Tenant, p.Namespace).Scan(&fenced); err != nil {
		return err
	}
	if fenced {
		return ErrDenied
	}
	return nil
}
func activeRelease(ctx context.Context, tx pgx.Tx, p Principal, id string) error {
	if err := lockOps(ctx, tx, p, "release/"+id, false); err != nil {
		return err
	}
	var retired bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT FROM wf.retirement WHERE tenant=$1 AND ns=$2 AND release_id=$3)", p.Tenant, p.Namespace, id).Scan(&retired); err != nil {
		return err
	}
	if retired {
		return kernel.ErrConflict
	}
	return nil
}
