package store

import (
	"context"

	"github.com/jackc/pgx/v5"

	"example.com/tessora/examples/procurement"
	"example.com/tessora/internal/kernel"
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

// Retire blocks fresh starts while keeping the immutable release available
// for already admitted runs. Only a provisioned control principal may retire.
func (db Store) Retire(ctx context.Context, p Principal, id, key string) error {
	if p.Role != "release-admin" || p.Pool != "" {
		return ErrDenied
	}
	_, err := command(ctx, db, p, "retire", id, key, id, func(tx pgx.Tx) (string, error) {
		if err := lockOps(ctx, tx, p, "release/"+id, true); err != nil {
			return "", err
		}
		tag, err := tx.Exec(ctx, `INSERT INTO wf.retirement SELECT tenant,ns,id,$4,$5 FROM wf.releases WHERE tenant=$1 AND ns=$2 AND id=$3 AND graph->>'kind'='Workflow' ON CONFLICT DO NOTHING`, p.Tenant, p.Namespace, id, p.Actor, db.now())
		if err == nil && tag.RowsAffected() != 1 {
			return "", kernel.ErrConflict
		}
		return id, err
	})
	return err
}

// Fence is deliberately one-way. Commit the block before inspecting evidence,
// so corrupt snapshots cannot undo containment. Isolate the database from
// traffic until both this step and Quarantine have completed.
func (db Store) Fence(ctx context.Context, p Principal, epoch string) error {
	if p.Role != "recovery" || p.Pool != "" || epoch == "" {
		return ErrDenied
	}
	return db.transaction(ctx, p, func(tx pgx.Tx) error {
		if err := lockOps(ctx, tx, p, "restore", true); err != nil {
			return err
		}
		now := db.now()
		if _, err := tx.Exec(ctx, "INSERT INTO wf.recovery_fence VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING", p.Tenant, p.Namespace, epoch, now, p.Actor); err != nil {
			return err
		}
		if err := verifyFence(ctx, tx, p, epoch); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "DELETE FROM wf.login_state WHERE tenant=$1 AND ns=$2", p.Tenant, p.Namespace); err != nil {
			return err
		}
		for _, table := range []string{"auth_session", "grants", "upload_grant", "download_grant"} {
			if _, err := tx.Exec(ctx, "UPDATE wf."+table+" SET revoked_at=$3 WHERE tenant=$1 AND ns=$2 AND revoked_at IS NULL", p.Tenant, p.Namespace, now); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, `WITH stale AS (
 UPDATE wf.attempts SET disposition='FENCED' WHERE tenant=$1 AND ns=$2 AND disposition IS NULL RETURNING task_id,epoch)
 UPDATE wf.tasks t SET epoch=t.epoch+1 FROM stale WHERE tenant=$1 AND ns=$2 AND t.id=stale.task_id AND t.epoch=stale.epoch`, p.Tenant, p.Namespace)
		return err
	})
}
func verifyFence(ctx context.Context, tx pgx.Tx, p Principal, epoch string) error {
	var ok bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT FROM wf.recovery_fence WHERE tenant=$1 AND ns=$2 AND epoch=$3)", p.Tenant, p.Namespace, epoch).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return ErrDenied
	}
	return nil
}

// Quarantine never invokes Submit. Even PREPARED may have reached the
// provider after the snapshot. Resolution requires independent receipt lookup.
func (db Store) Quarantine(ctx context.Context, p Principal, epoch string) error {
	if p.Role != "recovery" || p.Pool != "" {
		return ErrDenied
	}
	return db.transaction(ctx, p, func(tx pgx.Tx) error {
		if err := lockOps(ctx, tx, p, "restore", true); err != nil {
			return err
		}
		if err := verifyFence(ctx, tx, p, epoch); err != nil {
			return err
		}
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
				return ErrEvidence
			}
			e, err := w.effect()
			if err != nil {
				return err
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
	})
}

// VerifyLedger requires an offline provider inventory dedicated to this scope.
// An extra post-backup write with no local intent also blocks recovery.
func (db Store) VerifyLedger(ctx context.Context, p Principal, epoch string) error {
	if p.Role != "recovery" || p.Pool != "" || db.ERP == nil {
		return ErrDenied
	}
	return db.transaction(ctx, p, func(tx pgx.Tx) error {
		if err := lockOps(ctx, tx, p, "restore", true); err != nil {
			return err
		}
		if err := verifyFence(ctx, tx, p, epoch); err != nil {
			return err
		}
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
				return ErrEvidence
			}
			expected[in] = receipt
		}
		if err = rows.Err(); err != nil {
			return err
		}
		if db.ERP.CheckInventory(expected) != nil {
			return ErrEvidence
		}
		return nil
	})
}

type QueueStats struct {
	Pool    string
	Pending int64
	Oldest  float64
}

// Backlog counts eligible unpublished and already dispatched queued work
// once. Keep metric cardinality independent of request and workflow fields.
func (db Store) Backlog(ctx context.Context, p Principal) ([]QueueStats, error) {
	var result []QueueStats
	err := db.scoped(ctx, p, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `WITH eligible AS (
 SELECT t.pool,o.due_at FROM wf.tasks t
 JOIN wf.runs r ON (r.tenant,r.ns,r.id)=(t.tenant,t.ns,t.run_id)
 JOIN wf.outbox o ON (o.tenant,o.ns,o.id)=(t.tenant,t.ns,t.dispatch_id)
 WHERE t.tenant=$1 AND t.ns=$2 AND t.state='QUEUED' AND r.state='RUNNING' AND o.due_at<=now())
 SELECT p.name,count(e.pool),coalesce(extract(epoch FROM now()-min(e.due_at)),0)::float8
 FROM (VALUES ('echo'),('length')) p(name) LEFT JOIN eligible e ON e.pool=p.name GROUP BY p.name`, p.Tenant, p.Namespace)
		if err != nil {
			return err
		}
		result, err = pgx.CollectRows(rows, pgx.RowToStructByPos[QueueStats])
		return err
	})
	return result, err
}

// VerifyArtifacts checks every retained object while the restored scope is
// isolated. A missing version or a byte mismatch leaves the fence in place.
func (db Store) VerifyArtifacts(ctx context.Context, p Principal, epoch string) error {
	if p.Role != "recovery" || p.Pool != "" || db.Objects == nil {
		return ErrDenied
	}
	return db.transaction(ctx, p, func(tx pgx.Tx) error {
		if err := verifyFence(ctx, tx, p, epoch); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT object_version,size,digest FROM wf.artifacts
 WHERE tenant=$1 AND ns=$2 AND status IN ('VERIFIED','COMMITTED')`, p.Tenant, p.Namespace)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var version, digest string
			var size int
			if err = rows.Scan(&version, &size, &digest); err != nil {
				return err
			}
			data, e := db.Objects.Read(ctx, version)
			if e != nil || len(data) != size || hash(string(data)) != digest {
				return ErrEvidence
			}
		}
		return rows.Err()
	})
}
