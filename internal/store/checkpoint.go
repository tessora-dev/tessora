package store

import (
	"context"
	"crypto/sha256"
	"example.com/tessora/internal/registry"
	"fmt"
	"github.com/jackc/pgx/v5"
	"time"
)

// PureCheckpoint is an offline, planned handoff. The recovery login seals the
// source before dump. A restored cell stays sealed until the out-of-band digest
// matches. A pre-existing regional recovery fence is never cleared.
func (db Store) PureCheckpoint(ctx context.Context, p Principal, epoch, expected string) (string, error) {
	if p.Pool != "" || p.Role != "recovery" || p.Actor != "recovery" || epoch == "" || len(epoch) > 128 || db.Effects != nil {
		return "", ErrDenied
	}
	var digest string
	err := db.transaction(ctx, p, func(tx pgx.Tx) error {
		if e := lockOps(ctx, tx, p, "restore", true); e != nil {
			return e
		}
		// Source identity is immutable across versions. A broker PubAck may
		// have no corresponding SQL firing yet, even in a quiet cell.
		brokerPin, e := registry.Digest([]any{"jetstream", time.Time{}, "", 0, ""})
		if e != nil {
			return e
		}
		var ok bool
		if e := tx.QueryRow(ctx, `SELECT session_user='recovery' AND current_user=session_user AND current_setting('transaction_isolation')='read committed'
 AND wf_security.single_cell()
 AND NOT EXISTS(SELECT FROM wf.trigger_cursor c LEFT JOIN wf.trigger_version v
 ON (v.tenant,v.ns,v.trigger_id)=(c.tenant,c.ns,c.id)
 WHERE c.tenant=$1 AND c.ns=$2 AND (v.source_pin IS NULL OR v.source_pin=$3))
 AND NOT EXISTS(SELECT FROM wf.restore_check WHERE tenant=$1 AND ns=$2 AND resumed)
 AND NOT EXISTS(SELECT FROM wf.trigger_transition WHERE tenant=$1 AND ns=$2)
 AND NOT EXISTS(SELECT FROM wf.trigger_drain WHERE tenant=$1 AND ns=$2)
 AND NOT EXISTS(SELECT FROM wf.tasks t JOIN wf.runs r ON (t.tenant,t.ns,t.run_id)=(r.tenant,r.ns,r.id)
 LEFT JOIN wf.attempts a ON (a.tenant,a.ns,a.task_id,a.epoch)=(t.tenant,t.ns,t.id,t.epoch)
 WHERE t.tenant=$1 AND t.ns=$2 AND t.state='RUNNING' AND
 (r.state<>'RUNNING' OR t.epoch NOT BETWEEN 1 AND 2 OR a.id IS NULL OR a.disposition IS NOT NULL))
 AND NOT EXISTS(SELECT FROM wf.recovery_fence WHERE tenant=$1 AND ns=$2)
 AND NOT EXISTS(SELECT FROM wf.effects WHERE tenant=$1 AND ns=$2)
 AND NOT EXISTS(SELECT FROM wf.effect_series WHERE tenant=$1 AND ns=$2)
 AND NOT EXISTS(SELECT FROM wf.artifacts WHERE tenant=$1 AND ns=$2)
 AND NOT EXISTS(SELECT FROM wf.agent_turn WHERE tenant=$1 AND ns=$2)
 AND NOT EXISTS(SELECT FROM wf.trigger_replica WHERE tenant=$1 AND ns=$2)
 AND NOT EXISTS(SELECT FROM wf.runs WHERE tenant=$1 AND ns=$2 AND (snapshot->>'Service' IS NOT NULL OR snapshot->>'Status' IS DISTINCT FROM state))
 AND NOT EXISTS(SELECT FROM wf.tasks WHERE tenant=$1 AND ns=$2 AND pool NOT IN ('echo','length'))
 AND NOT EXISTS(SELECT FROM wf.tasks t LEFT JOIN wf.outbox o ON (t.tenant,t.ns,t.dispatch_id)=(o.tenant,o.ns,o.id)
 WHERE t.tenant=$1 AND t.ns=$2 AND t.state='QUEUED' AND (o.envelope->>'taskId' IS DISTINCT FROM t.id OR o.envelope->>'dispatchId' IS DISTINCT FROM t.dispatch_id))
 AND NOT EXISTS(SELECT FROM wf.trigger_firing f LEFT JOIN wf.trigger_archive a USING(tenant,ns,trigger_id,event_id)
 WHERE f.tenant=$1 AND f.ns=$2 AND ((f.receipt IS NULL)=(a.receipt IS NULL) OR coalesce(f.receipt,a.receipt)->>'id' IS DISTINCT FROM f.run_id))`, p.Tenant, p.Namespace, brokerPin).Scan(&ok); e != nil {
			return e
		}
		if !ok {
			return ErrEvidence
		}
		// Require positive evidence for each source in addition to the
		// broker exclusion. A zero instant with a non-UTC offset can
		// have a distinct pin. Only canonical HTTP/custom pins are portable
		// for event cursors. Scheduled cursors have a next_at.
		var portable []string
		for _, kind := range []string{"webhook", "custom"} {
			pin, err := registry.Digest([]any{kind, time.Time{}, "", 0, ""})
			if err != nil {
				return err
			}
			portable = append(portable, pin)
		}
		var validSources bool
		if e := tx.QueryRow(ctx, `SELECT coalesce(bool_and(
 v.source_pin IS NOT NULL AND v.source_pin ~ '^[0-9a-f]{64}$'
 AND (c.next_at IS NOT NULL OR v.source_pin=ANY($3::text[]))), true)
 FROM wf.trigger_cursor c LEFT JOIN wf.trigger_version v
 ON (v.tenant,v.ns,v.trigger_id)=(c.tenant,c.ns,c.id)
 WHERE c.tenant=$1 AND c.ns=$2`, p.Tenant, p.Namespace, portable).Scan(&validSources); e != nil {
			return e
		}
		if !validSources {
			return ErrEvidence
		}
		if _, e := tx.Exec(ctx, "SET LOCAL TIME ZONE 'UTC'"); e != nil {
			return e
		}
		var dbname string
		if e := tx.QueryRow(ctx, "SELECT current_database()").Scan(&dbname); e != nil {
			return e
		}
		origin := dbname
		if expected == "" {
			// A lost response may be retried only for this exact sealed source.
			var prior string
			err := tx.QueryRow(ctx, "SELECT digest FROM wf.restore_check WHERE tenant=$1 AND ns=$2 AND epoch=$3 AND NOT resumed AND dbname=current_database()", p.Tenant, p.Namespace, epoch).Scan(&prior)
			if err == nil {
				digest = prior
				return nil
			}
			if err != pgx.ErrNoRows {
				return err
			}
			if e := admit(ctx, tx, p); e != nil {
				return e
			}
		} else {
			if e := tx.QueryRow(ctx, `SELECT s.dbname FROM wf.restore_check s WHERE tenant=$1 AND ns=$2 AND epoch=$3 AND digest=$4 AND NOT resumed AND dbname<>current_database()
 AND NOT EXISTS(SELECT FROM wf.restore_check WHERE tenant=$1 AND ns=$2 AND epoch=$3 AND resumed)`, p.Tenant, p.Namespace, epoch, expected).Scan(&origin); e != nil {
				return e
			}
		}
		// Stream a deterministic multiset of row hashes, including the empty tables.
		// No input, session or receipt bytes are printed or retained in the manifest.
		h := sha256.New()
		fmt.Fprintf(h, "tessora/pure/v1 %q %q %q %q", origin, p.Tenant, p.Namespace, epoch)
		for _, table := range []string{"releases", "runs", "visits", "tokens", "arrivals", "tasks", "attempts", "outputs", "history", "children", "timers", "signals", "human_task", "decision", "inbox", "outbox", "quarantine", "grants", "retirement", "sweep_retry", "trigger_cursor", "trigger_version", "trigger_budget", "trigger_capacity", "trigger_keys", "trigger_firing", "trigger_archive", "trigger_decision", "trigger_consent"} {
			fmt.Fprintf(h, "/%s/", table)
			rows, e := tx.Query(ctx, "SELECT sha256(convert_to(to_jsonb(r)::text,'UTF8')) FROM wf."+table+" r WHERE tenant=$1 AND ns=$2 ORDER BY 1", p.Tenant, p.Namespace)
			if e != nil {
				return e
			}
			for rows.Next() {
				var hash []byte
				if e = rows.Scan(&hash); e != nil {
					rows.Close()
					return e
				}
				h.Write(hash)
			}
			if e = rows.Err(); e != nil {
				return e
			}
		}
		digest = fmt.Sprintf("%x", h.Sum(nil))
		if expected != "" {
			if digest != expected {
				return ErrEvidence
			}
			if e := db.resumePure(ctx, tx, p); e != nil {
				return e
			}
		}
		_, e = tx.Exec(ctx, "INSERT INTO wf.restore_check(tenant,ns,epoch,digest,dbname,resumed) VALUES($1,$2,$3,$4,$5,$6)", p.Tenant, p.Namespace, epoch, digest, dbname, expected != "")
		return e
	})
	if err != nil {
		return "", err
	}
	return digest, nil
}

func (db Store) resumePure(ctx context.Context, tx pgx.Tx, p Principal) error {
	if _, e := tx.Exec(ctx, "DELETE FROM wf.login_state WHERE tenant=$1 AND ns=$2", p.Tenant, p.Namespace); e != nil {
		return e
	}
	for _, table := range []string{"auth_session", "grants", "upload_grant", "download_grant"} {
		if _, e := tx.Exec(ctx, "UPDATE wf."+table+" SET revoked_at=clock_timestamp() WHERE tenant=$1 AND ns=$2 AND revoked_at IS NULL", p.Tenant, p.Namespace); e != nil {
			return e
		}
	}
	rows, e := tx.Query(ctx, "SELECT run_id,id,epoch,pool FROM wf.tasks WHERE tenant=$1 AND ns=$2 AND state='RUNNING' ORDER BY run_id,id", p.Tenant, p.Namespace)
	if e != nil {
		return e
	}
	type pending struct {
		Run, ID string
		Epoch   int
		Pool    string
	}
	tasks, e := pgx.CollectRows(rows, pgx.RowToStructByPos[pending])
	if e != nil {
		return e
	}
	for _, t := range tasks {
		r, e := lockRun(ctx, tx, p, t.Run)
		if e != nil {
			return e
		}
		if r.state.Status != "RUNNING" || t.Epoch >= 3 || t.Epoch < 1 {
			return ErrEvidence
		}
		tag, e := tx.Exec(ctx, "UPDATE wf.attempts SET disposition='FENCED' WHERE tenant=$1 AND ns=$2 AND task_id=$3 AND epoch=$4 AND disposition IS NULL", p.Tenant, p.Namespace, t.ID, t.Epoch)
		if e != nil {
			return e
		}
		if tag.RowsAffected() != 1 {
			return ErrEvidence
		}
		s := r.state
		db.event(&s, "TASK_FENCED", Object{"taskId": t.ID, "epoch": t.Epoch})
		if e = db.requeuePure(ctx, tx, p, t.Run, t.ID, t.Pool, &s); e != nil {
			return e
		}
		if e = db.persist(ctx, tx, p, t.Run, r.state, s); e != nil {
			return e
		}
	}
	_, e = tx.Exec(ctx, `UPDATE wf.outbox o SET published_at=NULL,lease_until=NULL,owner_id=NULL FROM wf.tasks t
 WHERE o.tenant=$1 AND o.ns=$2 AND (o.tenant,o.ns,o.id)=(t.tenant,t.ns,t.dispatch_id) AND t.state='QUEUED'`, p.Tenant, p.Namespace)
	return e
}
