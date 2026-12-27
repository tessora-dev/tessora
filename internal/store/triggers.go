package store

import (
	"context"
	"errors"
	"time"

	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/registry"
	"example.com/tessora/sdk/go/trigger"
	"github.com/jackc/pgx/v5"
)

// Trigger is installed only by the scheduler host. No event selects a target.
type Trigger struct {
	ID      string    `json:"id"`
	Kind    string    `json:"kind"`
	Release string    `json:"release"`
	Limit   int       `json:"limit"`
	From    time.Time `json:"from,omitempty"`
	Batch   int       `json:"batch,omitempty"`
	Seconds int       `json:"seconds,omitempty"`
	Cron    string    `json:"cron,omitempty"`
	Source  string    `json:"source,omitempty"`
	Input   Object    `json:"input"`
	KeyHash string    `json:"-"`
}

func (d Trigger) Address(p Principal) trigger.Address {
	return trigger.Address{Tenant: p.Tenant, Namespace: p.Namespace, ID: d.ID, Kind: d.Kind}
}
func (d Trigger) pin(p Principal) (string, error) {
	if p.Pool != "" || p.Role != "trigger" || p.Actor != "trigger-"+d.ID || !d.Address(p).Valid() {
		return "", ErrDenied
	}
	return registry.Digest([]any{"trigger/v1", d, d.KeyHash})
}
func (d Trigger) first() (any, error) {
	if _, bound := d.Input["caseId"]; bound || d.Input != nil && !trigger.Portable(d.Input) {
		return nil, kernel.ErrInput
	}
	if d.Release == "" || d.Limit < 1 || d.Limit > 64 {
		return nil, kernel.ErrInput
	}
	switch d.Kind {
	case "custom", "webhook", "jetstream":
		if len(d.KeyHash) == 64 && d.Input == nil && d.Batch == 0 && d.From.IsZero() && d.Seconds == 0 && d.Cron == "" && d.Source == "" {
			return nil, nil
		}
	default:
		_, zone := d.From.Zone()
		if d.KeyHash != "" || zone != 0 || d.From.IsZero() || d.From.Nanosecond() != 0 || d.Batch < 1 || d.Batch > 64 || d.Input == nil {
			return nil, kernel.ErrInput
		}
		switch d.Kind {
		case "completion":
			if d.Source != "" && d.Source != d.Release && d.Seconds == 0 && d.Cron == "" {
				return nil, nil
			}
		case "interval":
			if d.Source == "" && d.Cron == "" && d.Seconds >= 1 && d.Seconds <= 31536000 {
				return d.From, nil
			}
		case "cron":
			if d.Source == "" && d.Seconds == 0 {
				return cronAt(d.Cron, d.From)
			}
		}
	}
	return nil, kernel.ErrInput
}

// Restart never resets the cursor or re-enables a disabled definition.
func (db Store) InstallTrigger(ctx context.Context, p Principal, d Trigger) error {
	pin, err := d.pin(p)
	if err != nil {
		return err
	}
	at, err := d.first()
	if err != nil {
		return err
	}
	return db.scoped(ctx, p, func(tx pgx.Tx) error {
		var stored string
		err := tx.QueryRow(ctx, "SELECT definition FROM wf.trigger_cursor WHERE tenant=$1 AND ns=$2 AND id=$3", p.Tenant, p.Namespace, d.ID).Scan(&stored)
		if err == nil {
			if stored != pin {
				return kernel.ErrConflict
			}
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if err := activeRelease(ctx, tx, p, d.Release); err != nil {
			return err
		}
		target, err := db.loadPlan(ctx, tx, p, d.Release)
		if err != nil {
			return err
		}
		if !target.Triggerable() || d.Input != nil && !target.AcceptsStart(d.Input) {
			return kernel.ErrInput
		}
		if err = db.admitTree(ctx, tx, p, target); err != nil {
			return err
		}
		if d.Source != "" {
			if _, err = db.loadPlan(ctx, tx, p, d.Source); err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, `INSERT INTO wf.trigger_cursor(tenant,ns,id,definition,next_at)
   VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`, p.Tenant, p.Namespace, d.ID, pin, at)
		if err != nil {
			return err
		}
		var same bool
		if err = tx.QueryRow(ctx, "SELECT definition=$4 FROM wf.trigger_cursor WHERE tenant=$1 AND ns=$2 AND id=$3", p.Tenant, p.Namespace, d.ID, pin).Scan(&same); err != nil {
			return err
		}
		if !same {
			return kernel.ErrConflict
		}
		return nil
	})
}

// Excluding all child and trigger-created runs makes completion edges single-hop.
// A receipt anti-join, rather than a timestamp watermark, tolerates late commits.
func (d Trigger) completion(ctx context.Context, tx pgx.Tx, p Principal) (string, error) {
	var id string
	err := tx.QueryRow(ctx, `SELECT r.id FROM wf.runs r JOIN wf.history h
 ON (r.tenant,r.ns,r.id)=(h.tenant,h.ns,h.run_id)
 WHERE r.tenant=$1 AND r.ns=$2 AND r.release_id=$3 AND r.state='COMPLETED'
 AND h.event_type='RUN_COMPLETED' AND h.created_at >= $4
 AND NOT EXISTS(SELECT FROM wf.children c WHERE (c.tenant,c.ns,c.child_id)=(r.tenant,r.ns,r.id))
 AND NOT EXISTS(SELECT FROM wf.trigger_firing f WHERE (f.tenant,f.ns,f.run_id)=(r.tenant,r.ns,r.id))
 AND NOT EXISTS(SELECT FROM wf.trigger_firing f WHERE (f.tenant,f.ns,f.trigger_id,f.event_id)=(r.tenant,r.ns,$5,r.id))
 ORDER BY h.created_at,r.id LIMIT 1`, p.Tenant, p.Namespace, d.Source, d.From, d.ID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return id, err
}

// FireTrigger processes one due slot or one authenticated external delivery.
// An empty successful result means no work. Backpressure leaves ownership with
// the sender, broker or durable cursor. No run or dedup record is written.
func (db Store) FireTrigger(ctx context.Context, p Principal, d Trigger, external *trigger.Event) (Run, error) {
	pin, err := d.pin(p)
	if err != nil {
		return Run{}, err
	}
	var out Run
	var rejected bool
	err = db.scoped(ctx, p, func(tx pgx.Tx) error {
		out, rejected = Run{}, false
		var next *time.Time
		var now time.Time
		err := tx.QueryRow(ctx, `SELECT next_at,clock_timestamp() FROM wf.trigger_cursor
  WHERE tenant=$1 AND ns=$2 AND id=$3 AND definition=$4 AND enabled FOR UPDATE`, p.Tenant, p.Namespace, d.ID, pin).Scan(&next, &now)
		if err != nil {
			return err
		}
		if db.Now != nil {
			now = db.now()
		}
		e := trigger.Event{Input: d.Input}
		switch d.Kind {
		case "completion":
			if external != nil {
				return ErrDenied
			}
			e.ID, err = d.completion(ctx, tx, p)
			if err != nil || e.ID == "" {
				return err
			}
		case "interval", "cron":
			if external != nil || next == nil {
				return ErrDenied
			}
			if next.After(now) {
				return nil
			}
			due := next.UTC()
			e.ID = due.Format(time.RFC3339)
			following := due.Add(time.Duration(d.Seconds) * time.Second)
			if d.Kind == "cron" {
				following, err = cronAt(d.Cron, due.Add(time.Minute))
				if err != nil {
					return err
				}
			}
			if _, err = tx.Exec(ctx, "UPDATE wf.trigger_cursor SET next_at=$4 WHERE tenant=$1 AND ns=$2 AND id=$3", p.Tenant, p.Namespace, d.ID, following); err != nil {
				return err
			}
		case "custom", "webhook", "jetstream":
			if external == nil || external.ID == "" || external.Input == nil {
				return kernel.ErrInput
			}
			if _, bound := external.Input["caseId"]; bound || !trigger.Portable(external.Input) {
				return kernel.ErrInput
			}
			e = *external
		default:
			return ErrDenied
		}
		digest, err := registry.Digest(e)
		if err != nil {
			return kernel.ErrInput
		}
		var prior string
		err = tx.QueryRow(ctx, `SELECT digest,receipt FROM wf.trigger_firing
   WHERE tenant=$1 AND ns=$2 AND trigger_id=$3 AND event_id=$4`, p.Tenant, p.Namespace, d.ID, e.ID).Scan(&prior, &out)
		if err == nil {
			if prior != digest {
				rejected = true
				_, err = tx.Exec(ctx, "INSERT INTO wf.quarantine(tenant,ns,source,id,digest) VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING", p.Tenant, p.Namespace, "trigger/"+d.ID, e.ID, digest)
			}
			return err
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		var running int
		err = tx.QueryRow(ctx, `SELECT count(*) FROM wf.trigger_firing f JOIN wf.runs r
   ON (r.tenant,r.ns,r.id)=(f.tenant,f.ns,f.run_id)
   WHERE f.tenant=$1 AND f.ns=$2 AND f.trigger_id=$3 AND r.state IN ('RUNNING','WAITING','PAUSING','PAUSED')`, p.Tenant, p.Namespace, d.ID).Scan(&running)
		if err != nil {
			return err
		}
		if running >= d.Limit {
			return ErrLimit
		}
		key, err := registry.Digest([]string{pin, e.ID})
		if err != nil {
			return err
		}
		out, err = db.startTx(ctx, tx, p, d.Release, "trigger/"+key, e.Input, true)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO wf.trigger_firing(tenant,ns,trigger_id,event_id,digest,run_id,receipt)
   VALUES($1,$2,$3,$4,$5,$6,$7)`, p.Tenant, p.Namespace, d.ID, e.ID, digest, out.ID, out)
		return err
	})
	if err != nil {
		return Run{}, err
	}
	if rejected {
		return Run{}, ErrReused
	}
	return out, nil
}
