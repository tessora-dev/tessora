package store

import (
	"context"
	"time"

	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/registry"
	"example.com/tessora/sdk/go/trigger"
	"github.com/jackc/pgx/v5"
)

type TriggerCommand struct {
	Expected    *int64                                       `json:"expected,omitempty"`
	Reference   string                                       `json:"reference,omitempty"`
	Capacity    int                                          `json:"capacity,omitempty"`
	Fingerprint string                                       `json:"fingerprint,omitempty"`
	Before      time.Time                                    `json:"before,omitempty"`
	Batch       int                                          `json:"batch,omitempty"`
	Probe       func(context.Context, string) (int64, error) `json:"-"`

	Action   string        `json:"action"`
	Version  int           `json:"version"`
	Event    trigger.Event `json:"event"`
	CaseID   string        `json:"caseId"`
	Revision int64         `json:"revision"`
}

// Consent identifies a single exact event. No sender chooses an actor,
// revision, or case. Revalidate both mutable records under lock.
func (db Store) consent(ctx context.Context, tx pgx.Tx, p Principal, d Trigger, id, digest string, input Object) (Principal, Object, error) {
	var key string
	var rev int64
	err := tx.QueryRow(ctx, `SELECT g.owner_id,g.case_id,g.case_revision FROM wf.trigger_consent g
 JOIN wf.member m ON (m.tenant,m.ns,m.actor,m.revision)=(g.tenant,g.ns,g.owner_id,g.member_revision)
 JOIN wf.case_record c ON (c.tenant,c.ns,c.id,c.owner_id,c.revision)=(g.tenant,g.ns,g.case_id,g.owner_id,g.case_revision)
 WHERE g.tenant=$1 AND g.ns=$2 AND g.trigger_id=$3 AND g.version=$4 AND g.event_id=$5 AND g.digest=$6
 AND m.active AND c.status='ACTIVE' AND g.expires_at>clock_timestamp() ORDER BY g.expires_at DESC LIMIT 1 FOR SHARE OF m,c`, p.Tenant, p.Namespace, d.ID, d.Version, id, digest).Scan(&p.Actor, &key, &rev)
	if err == nil {
		input["caseId"] = key
		input["revision"] = float64(rev)
	}
	return p, input, err
}

func (db Store) TriggerControl(ctx context.Context, p Principal, c Credentials, d Trigger, cmd TriggerCommand) (any, error) {
	return db.access(ctx, p, c, "triggerControl", d.ID+"/"+cmd.Action+"/"+cmd.Event.ID, func(tx pgx.Tx, i identity) (any, error) {
		if cmd.Version != d.Version || cmd.Action != "grant" && i.Role != "workflow-operator" {
			return nil, ErrDenied
		}
		pin, err := d.pin(p)
		if err != nil {
			return nil, err
		}
		if cmd.Action == "status" {
			return d.stats(ctx, tx, p, pin)
		}
		switch cmd.Action {
		case "quota", "stageKey", "cutoverKey", "retireKey", "archive":
			return d.govern(ctx, tx, p, i, cmd, db.now)
		}
		if d.Kind == "completion" {
			if cmd.Action != "replay" || cmd.Event.ID == "" || cmd.Event.Input != nil {
				return nil, kernel.ErrInput
			}
		} else if !cmd.Event.Valid() {
			return nil, kernel.ErrInput
		}
		digest, err := registry.Digest(cmd.Event)
		if err != nil {
			return nil, kernel.ErrInput
		}
		switch cmd.Action {
		case "grant":
			if !d.Case || cmd.Event.Input["caseRef"] != d.Address(p).CaseRef(i.Actor, cmd.CaseID) || cmd.CaseID == "" || cmd.Revision <= 0 {
				return nil, ErrDenied
			}
			if _, err = d.lock(ctx, tx, p); err != nil {
				return nil, err
			}
			input, err := d.project(cmd.Event.Input)
			if err != nil {
				return nil, ErrDenied
			}
			_, err = tx.Exec(ctx, `INSERT INTO wf.trigger_consent(tenant,ns,trigger_id,version,event_id,digest,owner_id,member_revision,case_id,case_revision,expires_at)
 SELECT tenant,ns,$3,$4,$5,$6,owner_id,$8,id,revision,$11 FROM wf.case_record
 WHERE tenant=$1 AND ns=$2 AND owner_id=$7 AND id=$9 AND revision=$10 AND status='ACTIVE' ON CONFLICT DO NOTHING`, p.Tenant, p.Namespace, d.ID, d.Version, cmd.Event.ID, digest, i.Actor, i.revision, cmd.CaseID, cmd.Revision, i.expiry)
			if err != nil {
				return nil, err
			}
			owner, mapped, err := db.consent(ctx, tx, p, d, cmd.Event.ID, digest, input)
			if err != nil {
				return nil, err
			}
			if i.Actor != owner.Actor || mapped["caseId"] != cmd.CaseID || mapped["revision"] != float64(cmd.Revision) {
				return nil, ErrDenied
			}
			return Object{"granted": digest}, nil
		case "replay":
			run, disposition, err := db.fire(ctx, tx, p, d, &cmd.Event, i.Actor, "")
			if err != nil {
				return nil, err
			}
			return run, disposition
		default:
			return nil, kernel.ErrInput
		}
	})
}

func (d Trigger) stats(ctx context.Context, tx pgx.Tx, p Principal, pin string) (Object, error) {
	var next *time.Time
	var enabled, overdue bool
	var running, total, dead, filtered int
	var samples []Object
	err := tx.QueryRow(ctx, `WITH failures AS (
 SELECT a.* FROM wf.trigger_decision a WHERE tenant=$1 AND ns=$2 AND trigger_id=$3 AND disposition='DEAD'
 AND NOT EXISTS (SELECT FROM wf.trigger_firing f WHERE (f.tenant,f.ns,f.trigger_id,f.event_id)=(a.tenant,a.ns,a.trigger_id,a.event_id)))
 SELECT enabled,next_at,coalesce(next_at<=clock_timestamp(),false),
 (SELECT count(*) FROM failures),
 (SELECT jsonb_agg(s) FROM (SELECT event_id,digest,version,recorded_at FROM failures ORDER BY recorded_at,event_id LIMIT 50) s),
 (SELECT count(*) FROM wf.trigger_decision WHERE tenant=$1 AND ns=$2 AND trigger_id=$3 AND disposition='FILTERED')
 FROM wf.trigger_cursor WHERE tenant=$1 AND ns=$2 AND id=$3 AND
 $4=(SELECT definition FROM wf.trigger_version WHERE tenant=$1 AND ns=$2 AND trigger_id=$3 ORDER BY version DESC LIMIT 1)`, p.Tenant, p.Namespace, d.ID, pin).Scan(&enabled, &next, &overdue, &dead, &samples, &filtered)
	if err != nil {
		return nil, err
	}
	running, total, err = d.running(ctx, tx, p)
	if err != nil {
		return nil, err
	}
	capacity, gen, err := d.budget(ctx, tx, p)
	if err != nil {
		return nil, err
	}
	var archived int
	if err = tx.QueryRow(ctx, "SELECT count(*) FROM wf.trigger_archive WHERE tenant=$1 AND ns=$2 AND trigger_id=$3", p.Tenant, p.Namespace, d.ID).Scan(&archived); err != nil {
		return nil, err
	}
	report := Object{"archived": archived, "quotaGeneration": gen, "version": d.Version, "definition": pin, "enabled": enabled, "nextAt": next, "overdue": overdue, "active": running, "limit": d.Limit, "scopeActive": total, "quota": capacity, "dead": dead, "samples": samples, "filtered": filtered}
	if d.Kind == "completion" {
		var n int
		if err := tx.QueryRow(ctx, "SELECT count(*)"+completionCandidates, p.Tenant, p.Namespace, d.Source, d.From, d.ID, d.Chained, d.Release, "").Scan(&n); err != nil {
			return nil, err
		}
		report["pending"] = n
	}
	if d.external() {
		keys, err := d.keys(ctx, tx, p)
		if err != nil {
			return nil, err
		}
		report["keys"] = keys
	}
	if d.Kind == "jetstream" {
		var n int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM wf.quarantine WHERE tenant=$1 AND ns=$2 AND source=$3", p.Tenant, p.Namespace, "trigger-wire/"+d.ID).Scan(&n); err != nil {
			return nil, err
		}
		report["wireRejected"] = n
	}
	return report, nil
}

// Rejected wire messages have no trusted event ID. Keep their stream
// position and body hash separate from authenticated, replayable events.
func (db Store) QuarantineTrigger(ctx context.Context, p Principal, d Trigger, gen int64, seq, digest string) error {
	return db.scoped(ctx, p, func(tx pgx.Tx) error {
		if _, err := d.lock(ctx, tx, p); err != nil {
			return err
		}
		k, err := d.keys(ctx, tx, p)
		if err != nil {
			return err
		}
		if k.Generation != gen {
			return kernel.ErrConflict
		}
		_, err = tx.Exec(ctx, `INSERT INTO wf.quarantine(tenant,ns,source,id,digest) VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`, p.Tenant, p.Namespace, "trigger-wire/"+d.ID, seq, digest)
		return err
	})
}

func (db Store) CheckTriggerVersion(ctx context.Context, p Principal, d Trigger) error {
	// Disabled rules retain their version and may restart with pending work.
	pin, err := d.pin(p)
	if err != nil {
		return err
	}
	return db.scoped(ctx, p, func(tx pgx.Tx) error {
		var current string
		err := tx.QueryRow(ctx, `SELECT definition FROM wf.trigger_version WHERE tenant=$1 AND ns=$2 AND trigger_id=$3 ORDER BY version DESC LIMIT 1`, p.Tenant, p.Namespace, d.ID).Scan(&current)
		if err != nil {
			return err
		}
		if pin != current {
			return kernel.ErrConflict
		}
		return nil
	})
}
