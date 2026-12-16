package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// A closed case is retained indefinitely until its owner supplies a deadline.
// Active roots keep every transitive input, even after its own deadline.
const collectible = `WITH RECURSIVE live(id) AS (
 SELECT id FROM (
 SELECT id FROM wf.artifacts WHERE tenant=$1 AND ns=$2 AND hold
 UNION SELECT artifact_id FROM wf.artifact_root WHERE tenant=$1 AND ns=$2
 UNION SELECT d.artifact_id FROM wf.case_document d JOIN wf.case_record c
 ON (c.tenant,c.ns,c.id)=(d.tenant,d.ns,d.case_id)
 WHERE c.tenant=$1 AND c.ns=$2 AND (c.status='ACTIVE' OR c.hold OR c.retain_until IS NULL OR c.retain_until>$3)
 UNION SELECT artifact_id FROM wf.download_grant WHERE tenant=$1 AND ns=$2 AND revoked_at IS NULL AND expiry>$3
 ) roots
 UNION
 SELECT l.parent_id FROM wf.lineage l JOIN live ON live.id=l.child_id WHERE l.tenant=$1 AND l.ns=$2
)
SELECT a.id FROM wf.artifacts a WHERE a.tenant=$1 AND a.ns=$2
 AND a.status<>'TOMBSTONE' AND a.expires_at<=$3 AND NOT EXISTS(SELECT FROM live WHERE live.id=a.id)`

// Sweep fences ownership in SQL before issuing the idempotent S3 delete.
// If interrupted, DELETING prevents new readers and resumes on the next pass.
func (db Store) Sweep(ctx context.Context, p Principal) error {
	if db.Objects == nil {
		return ErrStorage
	}
	if p.Pool != "" {
		return ErrDenied
	}
	var ids []string
	err := db.scoped(ctx, p, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, collectible+" ORDER BY a.expires_at,a.id LIMIT 128", p.Tenant, p.Namespace, db.now())
		if err != nil {
			return err
		}
		ids, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	})
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := db.collect(ctx, p, id); err != nil {
			return err
		}
	}
	return nil
}

func (db Store) collect(ctx context.Context, p Principal, id string) error {
	var version string
	err := db.scoped(ctx, p, func(tx pgx.Tx) error {
		version = ""
		var key string
		err := tx.QueryRow(ctx, "SELECT object_version FROM wf.artifacts WHERE tenant=$1 AND ns=$2 AND id=$3 AND status<>'TOMBSTONE' FOR UPDATE SKIP LOCKED", p.Tenant, p.Namespace, id).Scan(&key)
		if err == pgx.ErrNoRows {
			return nil
		}
		if err != nil {
			return err
		}
		var eligible bool
		err = tx.QueryRow(ctx, "SELECT EXISTS("+collectible+" AND a.id=$4)", p.Tenant, p.Namespace, db.now(), id).Scan(&eligible)
		if err != nil || !eligible {
			return err
		}
		version = key
		_, err = tx.Exec(ctx, "UPDATE wf.artifacts SET status='DELETING' WHERE tenant=$1 AND ns=$2 AND id=$3", p.Tenant, p.Namespace, id)
		return err
	})
	if err != nil || version == "" {
		return err
	}
	timeout, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err = db.Objects.Delete(timeout, version); err != nil {
		return err
	}
	return db.scoped(ctx, p, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE wf.artifacts SET status='TOMBSTONE',deleted_at=$4 WHERE tenant=$1 AND ns=$2 AND id=$3 AND status='DELETING'", p.Tenant, p.Namespace, id, db.now())
		return err
	})
}
