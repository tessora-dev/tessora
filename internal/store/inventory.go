package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"example.com/tessora/internal/registry"
	"example.com/tessora/sdk/go/trigger"
)

// Input comes from a trusted custodian, never a workflow or public route.
// Entries are ordered by original stream sequence, starting at 1.
type EventCut struct {
	Rule    Trigger
	Created time.Time
	Events  []CutReceipt
}
type CutReceipt = trigger.CutReceipt
type Capture struct {
	Cuts    []EventCut
	Inspect func(context.Context, trigger.Address, EventCut, string, func(uint64, trigger.Event) error) (uint64, error)
}
type ingressReceipt struct {
	ID, Pin, Inventory    string
	Last, Floor, Replayed uint64
}

func (db Store) capture(ctx context.Context, tx pgx.Tx, p Principal, c Capture) ([]ingressReceipt, error) {
	var receipts []ingressReceipt
	if len(c.Cuts) > 64 {
		return nil, ErrLimit
	}
	seen := map[string]bool{}
	var approved []string
	for _, kind := range []string{"webhook", "custom"} {
		f, e := registry.Digest([]any{kind, time.Time{}, "", 0, ""})
		if e != nil {
			return nil, e
		}
		approved = append(approved, f)
	}
	brokerPin, e := registry.Digest([]any{"jetstream", time.Time{}, "", 0, ""})
	if e != nil {
		return nil, e
	}
	total := 0
	for _, cut := range c.Cuts {
		d := cut.Rule
		total += len(cut.Events)
		if seen[d.ID] || total > 10000 || d.Case || d.Managed() || (d.Kind != "jetstream" && d.Kind != "completion") {
			return nil, ErrEvidence
		}
		seen[d.ID] = true
		actor := p
		actor.Role, actor.Actor = "trigger", "trigger-"+d.ID
		keys, err := d.keys(ctx, tx, actor)
		if err != nil {
			return nil, err
		}
		if d.Kind == "jetstream" {
			if keys.Phase != "single" || keys.Current == "" || cut.Created.IsZero() || c.Inspect == nil {
				return nil, ErrEvidence
			}
			d.KeyHash = keys.Anchor
		} else if len(cut.Events) != 0 || !cut.Created.IsZero() {
			return nil, ErrEvidence
		}
		pin, err := d.pin(actor)
		if err != nil {
			return nil, err
		}
		origin, err := registry.Digest([]any{d.Kind, d.From, d.Cron, d.Seconds, d.Source})
		if err != nil {
			return nil, err
		}
		if d.Kind == "jetstream" && origin != brokerPin {
			return nil, ErrEvidence
		}
		var matches bool
		if err = tx.QueryRow(ctx, `SELECT definition=$4 AND source_pin=$5 AND version=$6 FROM wf.trigger_version
 WHERE tenant=$1 AND ns=$2 AND trigger_id=$3 ORDER BY version DESC LIMIT 1`, p.Tenant, p.Namespace, d.ID, pin, origin, d.Version).Scan(&matches); err != nil || !matches {
			return nil, ErrEvidence
		}
		activity := ingressReceipt{ID: d.ID, Pin: origin}
		activity.Inventory, err = registry.Digest(cut)
		if err != nil {
			return nil, err
		}
		if d.Kind == "jetstream" {
			activity.Last = uint64(len(cut.Events))
			// Replay the unacknowledged suffix through the ordinary admission
			// path inside the seal. A later error rolls back all firings. The old
			// broker receives no acknowledgment or other mutation.
			activity.Floor, err = c.Inspect(ctx, d.Address(actor), cut, keys.Current, func(seq uint64, ev trigger.Event) error {
				if seq == 0 || seq > activity.Last {
					return ErrEvidence
				}
				receipt, err := ev.Receipt()
				if err != nil || cut.Events[seq-1] != receipt {
					return ErrEvidence
				}
				_, result, err := db.fire(ctx, tx, actor, d, &ev, "", keys.Current)
				if err != nil {
					return err
				}
				if result != nil && result != ErrDead && result != ErrFiltered && result != ErrReused {
					return result
				}
				activity.Replayed++
				return nil
			})
			if err != nil {
				return nil, err
			}
			if activity.Floor > activity.Last {
				return nil, ErrEvidence
			}
			if err = verifyCut(ctx, tx, p, cut); err != nil {
				return nil, err
			}
		}
		receipts = append(receipts, activity)
	}
	// Bind exemptions to a specific rule, never grant a blanket exception
	// to all rules having the same source fingerprint.
	rows, err := tx.Query(ctx, `SELECT DISTINCT c.id,c.next_at IS NOT NULL,coalesce(v.source_pin,'') FROM wf.trigger_cursor c FULL JOIN wf.trigger_version v ON (c.tenant,c.ns,c.id)=(v.tenant,v.ns,v.trigger_id) WHERE coalesce(c.tenant,v.tenant)=$1 AND coalesce(c.ns,v.ns)=$2`, p.Tenant, p.Namespace)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, pin string
		var scheduled bool
		if err = rows.Scan(&id, &scheduled, &pin); err != nil {
			return nil, err
		}
		if len(pin) != 64 {
			return nil, ErrEvidence
		}
		if (scheduled && pin != brokerPin) || pin == approved[0] || pin == approved[1] {
			continue
		}
		var found bool
		for _, r := range receipts {
			if r.ID == id && r.Pin == pin {
				found = true
			}
		}
		if !found {
			return nil, ErrEvidence
		}
	}
	return receipts, rows.Err()
}

func (db Store) checkResources(ctx context.Context, tx pgx.Tx, p Principal) error {
	report, e := db.inspectPack(ctx, tx, p, db.Pack)
	if e != nil {
		return e
	}
	if report.Broken != 0 || report.Unsupported != 0 {
		return ErrEvidence
	}
	rows, e := tx.Query(ctx, `SELECT object_version,size,digest,status FROM wf.artifacts WHERE tenant=$1 AND ns=$2 AND status<>'TOMBSTONE'`, p.Tenant, p.Namespace)
	if e != nil {
		return e
	}
	defer rows.Close()
	for rows.Next() {
		var a artifact
		if e = rows.Scan(&a.version, &a.size, &a.digest, &a.status); e != nil {
			return e
		}
		if a.status != "COMMITTED" && a.status != "VERIFIED" {
			return ErrEvidence
		}
		if _, e = db.read(ctx, a); e != nil {
			return e
		}
	}
	return rows.Err()
}

// Compare the two sets in one query. Multiple deliveries with identical
// content share a receipt. A conflict needs both the original disposition
// and an exact quarantine entry. A missing frame alone proves nothing.
func verifyCut(ctx context.Context, tx pgx.Tx, p Principal, cut EventCut) error {
	items := cut.Events
	if items == nil {
		items = []CutReceipt{}
	}
	var ok bool
	err := tx.QueryRow(ctx, `WITH inventory(id,digest) AS (
   SELECT DISTINCT "ID","Digest" FROM jsonb_to_recordset($4::jsonb) AS e("ID" text,"Digest" text)
 ), accepted(id,digest) AS (
   SELECT event_id,digest FROM wf.trigger_firing WHERE tenant=$1 AND ns=$2 AND trigger_id=$3
   UNION SELECT event_id,digest FROM wf.trigger_decision WHERE tenant=$1 AND ns=$2 AND trigger_id=$3
 ), evidence AS (
   SELECT * FROM accepted
   UNION SELECT q.id,q.digest FROM wf.quarantine q
   JOIN accepted a ON a.id=q.id AND a.digest<>q.digest
   WHERE q.tenant=$1 AND q.ns=$2 AND q.source='trigger/'||$3
 )
 SELECT NOT EXISTS(TABLE inventory EXCEPT TABLE evidence)
 AND NOT EXISTS(TABLE evidence EXCEPT TABLE inventory)
 AND NOT EXISTS(SELECT FROM wf.quarantine WHERE tenant=$1 AND ns=$2 AND source='trigger-wire/'||$3)`, p.Tenant, p.Namespace, cut.Rule.ID, items).Scan(&ok)
	if err != nil {
		return err
	}
	if !ok {
		return ErrEvidence
	}
	return nil
}
