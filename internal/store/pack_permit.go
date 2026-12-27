package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// Revocation takes an exclusive row lock. Work admitted first commits
// before revocation; subsequent operations cannot use a cached receipt.
func (db Store) checkPackPermit(ctx context.Context, tx pgx.Tx, p Principal) error {
	v := db.Pack.Permit()
	if v.Digest == "" {
		var reserved bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT FROM wf.pack_permit WHERE tenant=$1 AND ns=$2 UNION ALL SELECT FROM wf.pack_publisher WHERE tenant=$1 AND ns=$2)", p.Tenant, p.Namespace).Scan(&reserved); err != nil {
			return err
		}
		if reserved {
			return ErrDenied
		}
		return nil
	}
	if v.Tenant != p.Tenant || v.Namespace != p.Namespace {
		return ErrDenied
	}
	// Only pure namespaces may use signed workers. Keep operator reads and
	// cancellation available even when approval has ended.
	if db.Application != nil || db.Effects != nil || db.Agents {
		return ErrDenied
	}
	if db.permitMaintenance {
		return nil
	}
	var active bool
	b := db.Pack.Provenance()
	err := tx.QueryRow(ctx, `SELECT p.revoked_at IS NULL FROM wf.pack_permit p
 WHERE p.tenant=$1 AND p.ns=$2 AND p.digest=$3 AND p.publisher=$4
 AND (($5='' AND p.release_sha256 IS NULL AND p.source_sha256 IS NULL)
 OR (p.release_sha256=$5 AND p.source_sha256=$6 AND EXISTS(
 SELECT FROM wf.pack_publisher d WHERE d.tenant=p.tenant AND d.ns=p.ns AND d.publisher=p.publisher
 AND d.developer=$7 AND d.builder=$8 AND d.revoked_at IS NULL)))
 FOR SHARE OF p`, p.Tenant, p.Namespace, v.Digest, v.Publisher, b.ReleaseSHA256, b.SourceSHA256, b.Developer, b.Builder).Scan(&active)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrDenied
	}
	if err != nil {
		return err
	}
	if !active {
		return ErrDenied
	}
	// Sample the database clock after obtaining the lock.
	err = tx.QueryRow(ctx, `SELECT extract(epoch FROM clock_timestamp()) <@ numrange($1::numeric,$2::numeric,'[)')`, v.NotBefore, v.Expires).Scan(&active)
	if err != nil {
		return err
	}
	if !active {
		return ErrDenied
	}
	return nil
}
