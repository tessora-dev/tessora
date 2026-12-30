package store

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

var ErrAlreadyActive = errors.New("HANDOFF_ALREADY_ACTIVE")

// PureCheckpoint is an offline, planned handoff. The recovery login seals the
// source before dump. A restored cell stays sealed until the out-of-band digest
// matches. A pre-existing regional recovery fence is never cleared.
func (db Store) PureCheckpoint(ctx context.Context, p Principal, epoch, expected string) (string, error) {
	return db.PlannedCheckpoint(ctx, p, epoch, expected, Capture{})
}

// PlannedCheckpoint validates an operator inventory while sealing. Resume
// uses the archived inventory and the separately retained digest only.
func (db Store) PlannedCheckpoint(ctx context.Context, p Principal, epoch, expected string, c Capture) (string, error) {
	if p.Pool != "" || p.Role != "recovery" || p.Actor != "recovery" || epoch == "" || len(epoch) > 128 || db.Effects != nil || db.Application != nil || db.Agents || db.permitMaintenance {
		return "", ErrDenied
	}
	if err := db.CheckBinding(ctx, p, "recovery"); err != nil {
		return "", err
	}
	var token, digest string
	if expected != "" {
		if len(expected) != 64 || len(c.Cuts) != 0 {
			return "", ErrEvidence
		}
		var err error
		token, err = db.target(ctx, p, epoch, expected)
		if err != nil {
			return "", err
		}
	}
	err := db.transaction(ctx, p, func(tx pgx.Tx) error {
		if err := lockOps(ctx, tx, p, "restore", true); err != nil {
			return err
		}
		if _, e := tx.Exec(ctx, "SET LOCAL TIME ZONE 'UTC'"); e != nil {
			return e
		}
		var dbname, inventory string
		var oid uint32
		if e := tx.QueryRow(ctx, "SELECT datname,oid FROM pg_database WHERE datname=current_database()").Scan(&dbname, &oid); e != nil {
			return e
		}
		witness, authority, e := db.witness(ctx, tx, p, dbname, oid)
		if e != nil {
			return e
		}
		defer witness.Close(ctx)
		if expected != "" {
			var active bool
			if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT FROM wf.restore_check WHERE tenant=$1 AND ns=$2 AND epoch=$3 AND digest=$4 AND resumed AND dbname=current_database() AND database_id=$5 AND authority::text=$6)", p.Tenant, p.Namespace, epoch, expected, oid, authority).Scan(&active); err != nil {
				return err
			}
			if active {
				if err := admit(ctx, tx, p); err != nil {
					return err
				}
				if err := verifyWinner(ctx, witness, expected, dbname, oid, token); err != nil {
					return err
				}
				return ErrAlreadyActive
			}
		}
		if err := db.handoffEligible(ctx, tx, p); err != nil {
			return err
		}
		origin, source := dbname, oid
		if expected == "" {
			var prior string
			err := tx.QueryRow(ctx, `SELECT digest FROM wf.restore_check WHERE tenant=$1 AND ns=$2 AND epoch=$3 AND NOT resumed AND dbname=current_database() AND database_id=$4 AND authority::text=$5`, p.Tenant, p.Namespace, epoch, oid, authority).Scan(&prior)
			if err == nil {
				digest = prior
				return nil
			}
			if err != pgx.ErrNoRows {
				return err
			}
			if err := admit(ctx, tx, p); err != nil {
				return err
			}
			events, err := db.capture(ctx, tx, p, c)
			if err != nil {
				return err
			}
			if len(events) > 0 {
				if err := db.handoffEligible(ctx, tx, p); err != nil {
					return err
				}
			}
			b, err := json.Marshal(events)
			if err != nil {
				return err
			}
			if err = tx.QueryRow(ctx, "SELECT $1::jsonb::text", string(b)).Scan(&inventory); err != nil {
				return err
			}
		} else {
			if err := tx.QueryRow(ctx, `SELECT dbname,database_id,inventory::text FROM wf.restore_check WHERE tenant=$1 AND ns=$2 AND epoch=$3 AND digest=$4 AND NOT resumed AND dbname<>current_database() AND database_id<>$5 AND authority::text=$6`, p.Tenant, p.Namespace, epoch, expected, oid, authority).Scan(&origin, &source, &inventory); err != nil {
				return err
			}
		}
		if err := db.checkResources(ctx, tx, p); err != nil {
			return err
		}
		// Stream a deterministic multiset of row hashes, including the empty tables.
		// No input, session or receipt bytes are printed or retained in the manifest.
		h := sha256.New()
		fmt.Fprintf(h, "tessora/pure/v2 %q %q %q %q %d %q %q %q", origin, p.Tenant, p.Namespace, epoch, source, authority, inventory, db.Pack.Manifest().Digest)
		for _, table := range []string{"releases", "runs", "visits", "tokens", "arrivals", "tasks", "attempts", "outputs", "history", "children", "timers", "signals", "human_task", "decision", "inbox", "outbox", "quarantine", "grants", "retirement", "sweep_retry", "trigger_cursor", "trigger_version", "trigger_budget", "trigger_capacity", "trigger_keys", "trigger_firing", "trigger_archive", "trigger_decision", "trigger_consent", "member", "artifacts", "case_record", "case_document", "lineage", "invalidation", "artifact_root", "evidence_incident", "incident_policy", "reconciliation_record", "pack_event", "pack_permit", "pack_publisher", "auth_session", "action_session", "audit", "authority", "delegation", "flow_object", "flow_pin", "chain_position", "chain_batch", "upgrade_job", "upgrade_item", "upgrade_log", "upgrade_auto", "upgrade_traffic", "traffic_start"} {
			if table == "flow_object" || table == "flow_pin" || table == "chain_position" || table == "chain_batch" || table == "upgrade_job" || table == "upgrade_item" || table == "upgrade_log" || table == "upgrade_auto" || table == "upgrade_traffic" || table == "traffic_start" {
				// Preserve existing seal bytes when the extension contains no rows.
				var present bool
				if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT FROM wf."+table+" WHERE tenant=$1 AND ns=$2)", p.Tenant, p.Namespace).Scan(&present); err != nil {
					return err
				}
				if !present {
					continue
				}
			}
			if table == "authority" || table == "delegation" {
				var installed bool
				if err := tx.QueryRow(ctx, "SELECT to_regclass($1) IS NOT NULL", "wf."+table).Scan(&installed); err != nil {
					return err
				}
				if !installed {
					continue
				}
			}
			fmt.Fprintf(h, "/%s/", table)
			projection := "to_jsonb(r)"
			if table == "runs" {
				// A restore may issue fresh layout nonces. Seal application data only.
				projection = "(to_jsonb(r)-'event_stamp'-'service_run'-'live_epoch')"
			}
			if table == "history" {
				projection = "(CASE WHEN r.live_prefix IS NULL THEN to_jsonb(r)-'live_prefix' ELSE to_jsonb(r) END -'chain_prev_id'-'chain_next_id')"
			}
			rows, e := tx.Query(ctx, "SELECT sha256(convert_to("+projection+"::text,'UTF8')) FROM wf."+table+" r WHERE tenant=$1 AND ns=$2 ORDER BY 1", p.Tenant, p.Namespace)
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
			if err := reserveTarget(ctx, witness, digest, dbname, oid, token); err != nil {
				return err
			}
		}
		_, e = tx.Exec(ctx, "INSERT INTO wf.restore_check(tenant,ns,epoch,digest,dbname,resumed,database_id,authority,inventory) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)", p.Tenant, p.Namespace, epoch, digest, dbname, expected != "", oid, authority, inventory)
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

func (db Store) handoffEligible(ctx context.Context, tx pgx.Tx, p Principal) error {
	var ok bool
	if e := tx.QueryRow(ctx, `SELECT session_user='recovery' AND current_user=session_user AND current_setting('transaction_isolation')='read committed'
 AND wf_security.single_cell()
 AND current_setting('synchronous_commit')='on'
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
 AND NOT EXISTS(SELECT FROM wf.effect_approval WHERE tenant=$1 AND ns=$2)
 AND NOT EXISTS(SELECT FROM wf.workflow_referral WHERE tenant=$1 AND ns=$2)
 AND NOT EXISTS(SELECT FROM wf.agent_turn WHERE tenant=$1 AND ns=$2)
 AND NOT EXISTS(SELECT FROM wf.trigger_replica WHERE tenant=$1 AND ns=$2)
 AND NOT EXISTS(SELECT FROM wf.runs WHERE tenant=$1 AND ns=$2 AND (snapshot->>'Service' IS NOT NULL OR snapshot->>'Status' IS DISTINCT FROM state))
 AND NOT EXISTS(SELECT FROM wf.tasks WHERE tenant=$1 AND ns=$2 AND NOT (pool=ANY($3::text[])))
 AND NOT EXISTS(SELECT FROM wf.tasks t LEFT JOIN wf.outbox o ON (t.tenant,t.ns,t.dispatch_id)=(o.tenant,o.ns,o.id)
 WHERE t.tenant=$1 AND t.ns=$2 AND t.state='QUEUED' AND (o.envelope->>'taskId' IS DISTINCT FROM t.id OR o.envelope->>'dispatchId' IS DISTINCT FROM t.dispatch_id))
 AND NOT EXISTS(SELECT FROM wf.trigger_firing f LEFT JOIN wf.trigger_archive a USING(tenant,ns,trigger_id,event_id)
 WHERE f.tenant=$1 AND f.ns=$2 AND ((f.receipt IS NULL)=(a.receipt IS NULL) OR coalesce(f.receipt,a.receipt)->>'id' IS DISTINCT FROM f.run_id))`, p.Tenant, p.Namespace, db.Pack.Pools()).Scan(&ok); e != nil {
		return e
	}
	if !ok {
		return ErrEvidence
	}

	return nil
}
