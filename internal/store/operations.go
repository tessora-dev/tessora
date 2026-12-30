package store

import (
	"context"

	"github.com/jackc/pgx/v5"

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
	return admission(ctx, tx, p, true)
}

// Regional recovery still needs authenticated operators. Planned handoff
// freezes login and audit writes too. Read the seal after acquiring its lock.
func admission(ctx context.Context, tx pgx.Tx, p Principal, regional bool) error {
	if err := lockOps(ctx, tx, p, "restore", false); err != nil {
		return err
	}
	var fenced bool
	if err := tx.QueryRow(ctx, `SELECT current_setting('transaction_isolation')<>'read committed'
 OR ($3 AND EXISTS(SELECT FROM wf.recovery_fence WHERE tenant=$1 AND ns=$2))
 OR EXISTS(SELECT FROM wf.restore_check s WHERE tenant=$1 AND ns=$2 AND NOT resumed
 AND NOT EXISTS(SELECT FROM wf.restore_check r JOIN wf.restore_target t USING(tenant,ns,epoch,digest,database_id)
 WHERE tenant=$1 AND ns=$2 AND epoch=s.epoch AND resumed AND digest=s.digest AND r.authority=s.authority
 AND r.dbname=current_database() AND database_id=(SELECT oid FROM pg_database WHERE datname=current_database())))`, p.Tenant, p.Namespace, regional).Scan(&fenced); err != nil {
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
	if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT FROM wf.retirement WHERE tenant=$1 AND ns=$2 AND release_id=$3) OR EXISTS(SELECT FROM wf.upgrade_job WHERE tenant=$1 AND ns=$2 AND source=$3 AND phase IN ('draining','paused','finished'))", p.Tenant, p.Namespace, id).Scan(&retired); err != nil {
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
		if err := protectTraffic(ctx, tx, p, id, ""); err != nil {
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

		if app := db.effects(p); app != nil {
			return app.Quarantine(ctx, tx)
		}
		// A deployment without the application can still fence a pure workflow.
		// Never attest an unresolved effect if its recovery handler is absent.
		var pending bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT FROM wf.effects WHERE tenant=$1 AND ns=$2 AND state IN ('PREPARED','UNKNOWN_OUTCOME'))", p.Tenant, p.Namespace).Scan(&pending); err != nil {
			return err
		}
		if pending {
			return ErrDenied
		}
		return nil
	})
}

// VerifyLedger requires an offline provider inventory dedicated to this scope.
// An extra post-backup write with no local intent also blocks recovery.
func (db Store) VerifyLedger(ctx context.Context, p Principal, epoch string) error {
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

		// A legacy application inventory cannot certify an independent effect series.
		var separate bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT FROM wf.effect_series WHERE tenant=$1 AND ns=$2)", p.Tenant, p.Namespace).Scan(&separate); err != nil {
			return err
		}
		if separate || db.Effects != nil {
			return ErrEvidence
		}
		app := db.effects(p)
		if app == nil {
			return ErrDenied
		}
		return app.VerifyLedger(ctx, tx)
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
 FROM unnest($3::text[]) p(name) LEFT JOIN eligible e ON e.pool=p.name GROUP BY p.name`, p.Tenant, p.Namespace, db.Pack.Pools())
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
