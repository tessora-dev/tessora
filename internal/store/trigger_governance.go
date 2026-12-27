package store

import (
	"context"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"example.com/tessora/internal/kernel"
	"github.com/jackc/pgx/v5"
)

// The statement after the advisory lock must see the last holder's commit.
// Reject session defaults that retain a pre-lock snapshot.
func lockTriggers(ctx context.Context, tx pgx.Tx, p Principal) error {
	var isolation string
	if err := tx.QueryRow(ctx, "SHOW transaction_isolation").Scan(&isolation); err != nil {
		return err
	}
	if isolation != "read committed" {
		return ErrDenied
	}
	return lockOps(ctx, tx, p, "trigger-budget", true)
}

// TriggerKeys holds public fingerprints, never key material.
type TriggerKeys struct {
	Anchor     string `json:"-"`
	Current    string `json:"current"`
	Previous   string `json:"previous,omitempty"`
	Generation int64  `json:"generation"`
	Phase      string `json:"phase"`
	Barrier    int64  `json:"barrier"`
}

func (k TriggerKeys) Accepts(hash string) bool {
	return hash != "" && (hash == k.Current || hash == k.Previous)
}
func (d Trigger) keys(ctx context.Context, tx pgx.Tx, p Principal) (TriggerKeys, error) {
	var k TriggerKeys
	err := tx.QueryRow(ctx, `SELECT anchor,current_hash,previous_hash,generation,phase,barrier FROM wf.trigger_keys WHERE tenant=$1 AND ns=$2 AND trigger_id=$3 AND version=$4 ORDER BY generation DESC LIMIT 1`, p.Tenant, p.Namespace, d.ID, d.Version).Scan(&k.Anchor, &k.Current, &k.Previous, &k.Generation, &k.Phase, &k.Barrier)
	if errors.Is(err, pgx.ErrNoRows) {
		return TriggerKeys{Anchor: d.KeyHash, Current: d.KeyHash, Phase: "single"}, nil
	}
	return k, err
}
func (db Store) TriggerKeySet(ctx context.Context, p Principal, d Trigger) (TriggerKeys, error) {
	var k TriggerKeys
	if _, err := d.pin(p); err != nil {
		return k, err
	}
	err := db.scoped(ctx, p, func(tx pgx.Tx) error { var err error; k, err = d.keys(ctx, tx, p); return err })
	return k, err
}

// The 024 capacity remains pinned. Later decisions are append-only.
func (d Trigger) budget(ctx context.Context, tx pgx.Tx, p Principal) (int, int64, error) {
	var capacity int
	var generation int64
	err := tx.QueryRow(ctx, `SELECT capacity,generation FROM wf.trigger_capacity WHERE tenant=$1 AND ns=$2 ORDER BY generation DESC LIMIT 1`, p.Tenant, p.Namespace).Scan(&capacity, &generation)
	if errors.Is(err, pgx.ErrNoRows) {
		return d.capacity(), 0, nil
	}
	return capacity, generation, err
}

func (d Trigger) govern(ctx context.Context, tx pgx.Tx, p Principal, i identity, c TriggerCommand, now func() time.Time) (any, error) {
	if i.Role != "workflow-operator" || !ticket.MatchString(c.Reference) {
		return nil, ErrDenied
	}
	if _, err := d.lock(ctx, tx, p); err != nil {
		return nil, err
	}
	if !i.expiry.After(now()) {
		return nil, ErrUnauthenticated
	}
	if d.replica.Plan != "" && c.Action != "archive" && c.Action != "quota" {
		return nil, ErrDenied
	}
	if c.Action == "archive" {
		if c.Batch < 1 || c.Batch > 500 || c.Before.IsZero() {
			return nil, kernel.ErrInput
		}
		tag, err := tx.Exec(ctx, `INSERT INTO wf.trigger_archive(tenant,ns,trigger_id,event_id,receipt,actor,reference)
 SELECT f.tenant,f.ns,f.trigger_id,f.event_id,f.receipt,$4,$5
 FROM wf.trigger_firing f JOIN wf.runs r ON (r.tenant,r.ns,r.id)=(f.tenant,f.ns,f.run_id)
 WHERE f.tenant=$1 AND f.ns=$2 AND f.trigger_id=$3 AND f.receipt IS NOT NULL
 AND f.fired_at<least($6,statement_timestamp()) AND r.state IN ('COMPLETED','REJECTED','FAILED','CANCELLED')
 ORDER BY f.fired_at,f.event_id LIMIT $7`, p.Tenant, p.Namespace, d.ID, i.Actor, c.Reference, c.Before, c.Batch)
		return Object{"archived": tag.RowsAffected()}, err
	}
	if c.Expected == nil {
		return nil, kernel.ErrInput
	}
	if c.Action == "quota" {
		if c.Capacity < 1 || c.Capacity > 4096 {
			return nil, kernel.ErrInput
		}
		_, gen, err := d.budget(ctx, tx, p)
		if err != nil {
			return nil, err
		}
		if gen != *c.Expected {
			return nil, kernel.ErrConflict
		}
		_, err = tx.Exec(ctx, `INSERT INTO wf.trigger_capacity(tenant,ns,generation,capacity,actor,reference) VALUES($1,$2,$3,$4,$5,$6)`, p.Tenant, p.Namespace, gen+1, c.Capacity, i.Actor, c.Reference)
		return Object{"quota": c.Capacity, "quotaGeneration": gen + 1}, err
	}
	if !d.external() || c.Probe == nil {
		return nil, ErrDenied
	}
	k, err := d.keys(ctx, tx, p)
	if err != nil {
		return nil, err
	}
	if k.Generation != *c.Expected {
		return nil, kernel.ErrConflict
	}
	switch c.Action {
	case "stageKey":
		if k.Phase != "single" || k.Accepts(c.Fingerprint) || len(c.Fingerprint) != 64 || strings.ToLower(c.Fingerprint) != c.Fingerprint {
			return nil, kernel.ErrInput
		}
		if _, e := hex.DecodeString(c.Fingerprint); e != nil {
			return nil, kernel.ErrInput
		}
		if err = d.freshKey(ctx, tx, p, c.Fingerprint); err != nil {
			return nil, err
		}
		if _, err = c.Probe(ctx, c.Fingerprint); err != nil {
			return nil, err
		}
		k.Current, k.Previous, k.Phase, k.Barrier = c.Fingerprint, k.Current, "overlap", 0
	case "cutoverKey":
		if k.Phase != "overlap" || k.Current != c.Fingerprint {
			return nil, kernel.ErrConflict
		}
		k.Barrier, err = c.Probe(ctx, k.Current)
		if err != nil {
			return nil, err
		}
		k.Phase = "draining"
	case "retireKey":
		if k.Phase != "draining" || k.Current != c.Fingerprint {
			return nil, kernel.ErrConflict
		}
		floor, e := c.Probe(ctx, k.Current)
		if e != nil {
			return nil, e
		}
		if floor < k.Barrier {
			return nil, kernel.ErrConflict
		}
		k.Phase = "single"
		k.Previous = ""
	default:
		return nil, kernel.ErrInput
	}
	k.Generation++
	_, err = tx.Exec(ctx, `INSERT INTO wf.trigger_keys(tenant,ns,trigger_id,version,generation,anchor,current_hash,previous_hash,phase,barrier,actor,reference)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`, p.Tenant, p.Namespace, d.ID, d.Version, k.Generation, k.Anchor, k.Current, k.Previous, k.Phase, k.Barrier, i.Actor, c.Reference)
	return k, err
}

// Register generation zero only after verifying the complete definition
// against its immutable pin. Re-installation cannot overwrite the anchor.
func (d Trigger) recordAnchor(ctx context.Context, tx pgx.Tx, p Principal) error {
	if _, err := tx.Exec(ctx, `INSERT INTO wf.trigger_keys(tenant,ns,trigger_id,version,generation,anchor,current_hash,previous_hash,phase,barrier,actor,reference)
 VALUES($1,$2,$3,$4,0,$5,$5,'','single',0,$6,'profile') ON CONFLICT DO NOTHING`, p.Tenant, p.Namespace, d.ID, d.Version, d.KeyHash, p.Actor); err != nil {
		return err
	}
	k, err := d.keys(ctx, tx, p)
	if err != nil {
		return err
	}
	if k.Anchor != d.KeyHash {
		return ErrEvidence
	}
	return nil
}

// 024 retained only a digest of the entire definition. Missing historical
// fingerprints require explicit owner backfill before accepting a new key.
func (d Trigger) freshKey(ctx context.Context, tx pgx.Tx, p Principal, f string) error {
	var missing, seen bool
	err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM wf.trigger_version v WHERE tenant=$1 AND ns=$2 AND trigger_id=$3
 AND NOT EXISTS(SELECT FROM wf.trigger_keys k WHERE (k.tenant,k.ns,k.trigger_id,k.version,k.generation)=(v.tenant,v.ns,v.trigger_id,v.version,0))),
 EXISTS(SELECT FROM wf.trigger_keys WHERE tenant=$1 AND ns=$2 AND trigger_id=$3 AND $4 IN(current_hash,previous_hash,anchor))`, p.Tenant, p.Namespace, d.ID, f).Scan(&missing, &seen)
	if err != nil {
		return err
	}
	if missing {
		return ErrEvidence
	}
	if seen {
		return ErrDenied
	}
	return nil
}
