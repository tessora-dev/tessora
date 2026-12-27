package store

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/registry"
	"example.com/tessora/sdk/go/trigger"
	"github.com/jackc/pgx/v5"
)

// Fleet membership is a trusted deployment input, never an HTTP parameter.
type Fleet struct {
	Current, Next       Trigger
	CurrentKey, NextKey string
	Replicas            []string
	Producers           map[string]string
}
type Replica struct{ Plan, Name, Boot string }
type Transition struct {
	Version, Step                int
	Plan, Predecessor, Challenge string
	Barrier                      int64
}

func (f Fleet) Bind(p Principal, name, boot string) (Replica, error) {
	var r Replica
	a, b := f.Current, f.Next
	pin, e := a.pin(p)
	if e != nil || !a.external() || a.Kind != b.Kind || a.ID != b.ID || a.Case || b.Case || a.Version+1 != b.Version || b.Previous != pin || a.KeyHash == "" || b.KeyHash != f.NextKey || b.capacity() != a.capacity() || boot == "" || len(f.Replicas) < 2 || len(f.Replicas) > 64 || len(f.Producers) < 1 || len(f.Producers) > 64 {
		return r, kernel.ErrInput
	}
	if e = b.validate(); e != nil {
		return r, e
	}
	if _, e = b.first(); e != nil {
		return r, e
	}
	seen := map[string]bool{}
	for _, id := range f.Replicas {
		if !fieldName.MatchString(id) || seen[id] {
			return r, kernel.ErrInput
		}
		seen[id] = true
	}
	if !seen[name] {
		return r, ErrDenied
	}
	keys := map[string]bool{}
	for id, s := range f.Producers {

		if !ValidReconciliationKey(s) || keys[s] || !fieldName.MatchString(id) {
			return r, kernel.ErrInput
		}
		keys[s] = true
	}
	plan, e := registry.Digest([]any{"fleet/v1", p.Tenant, p.Namespace, f})
	return Replica{plan, name, boot}, e
}

func fleetTransition(ctx context.Context, tx pgx.Tx, p Principal, id string) (Transition, error) {
	var t Transition
	err := tx.QueryRow(ctx, "SELECT version,step,plan,predecessor,challenge,barrier FROM wf.trigger_transition WHERE tenant=$1 AND ns=$2 AND trigger_id=$3 ORDER BY version DESC,step DESC LIMIT 1", p.Tenant, p.Namespace, id).Scan(&t.Version, &t.Step, &t.Plan, &t.Predecessor, &t.Challenge, &t.Barrier)
	if errors.Is(err, pgx.ErrNoRows) {
		err = nil
	}
	return t, err
}
func (d Trigger) fleetGuard(ctx context.Context, tx pgx.Tx, p Principal, pin string) (bool, error) {
	if !d.external() {
		return false, nil
	}
	t, e := fleetTransition(ctx, tx, p, d.ID)
	if e != nil {
		return false, e
	}
	if t.Step == 0 && d.replica.Plan == "" {
		return false, nil
	}
	r := d.replica
	if r.Plan == "" || (r.Plan != t.Plan && !(d.preload && (t.Step == 0 || t.Step == 3) && (t.Step == 0 || d.Version == t.Version))) {
		return false, kernel.ErrConflict
	}
	if e = liveReplica(ctx, tx, p, r, d.ID); e != nil {
		return false, e
	}
	return t.Step > 0 && t.Step < 3 && pin == t.Predecessor && t.Plan == r.Plan, nil
}

// Bound definitions are local copies. Session IDs cannot be supplied in rule JSON.
func (d Trigger) Managed() bool { return d.replica.Plan != "" }
func (f Fleet) Bound(r Replica) (Trigger, Trigger) {
	a, b := f.Current, f.Next
	a.replica = r
	b.replica = r
	a.preload = true
	return a, b
}

type DrainProof struct{ Producer, Signature string }

// Coordinate serializes promotion, proof collection and retirement with starts.
// Probe reads LastSeq after the last producer's proof, then AckFloor on a later tick.
func (db Store) Coordinate(ctx context.Context, p Principal, f Fleet, r Replica, join bool, proof *DrainProof, probe func(bool) (int64, error)) (Transition, error) {
	var t Transition
	expected, e := f.Bind(p, r.Name, r.Boot)
	if e != nil || expected != r {
		return t, ErrDenied
	}
	a, b := f.Bound(r)
	// Commit liveness independently. A broker probe failure cannot undo it.
	if proof != nil {
		state, e := db.FleetStatus(ctx, p, a.ID)
		if e != nil {
			return t, e
		}
		if !f.verifies(state, r, *proof) {
			return t, ErrDenied
		}
	}
	if proof == nil {
		if e := db.scoped(ctx, p, func(tx pgx.Tx) error {
			if e := lockTriggers(ctx, tx, p); e != nil {
				return e
			}
			tag, err := tx.Exec(ctx, `INSERT INTO wf.trigger_replica AS s VALUES($1,$2,$3,$4,$5,$6,clock_timestamp()+interval '15 seconds')
 ON CONFLICT(tenant,ns,trigger_id,plan,replica) DO UPDATE SET boot=excluded.boot,expires_at=excluded.expires_at
 WHERE s.boot=excluded.boot OR ($7 AND s.boot<>excluded.boot AND s.expires_at<=clock_timestamp())`, p.Tenant, p.Namespace, a.ID, r.Plan, r.Name, r.Boot, join)
			if err != nil {
				return err
			}
			if tag.RowsAffected() != 1 {
				return kernel.ErrConflict
			}

			return nil
		}); e != nil {
			return t, e
		}
	}
	err := db.scoped(ctx, p, func(tx pgx.Tx) error {
		if err := lockTriggers(ctx, tx, p); err != nil {
			return err
		}
		var err error
		t, err = fleetTransition(ctx, tx, p, a.ID)
		if err != nil {
			return err
		}
		var current string
		if err = tx.QueryRow(ctx, "SELECT definition FROM wf.trigger_version WHERE tenant=$1 AND ns=$2 AND trigger_id=$3 ORDER BY version DESC LIMIT 1", p.Tenant, p.Namespace, a.ID).Scan(&current); err != nil {
			return err
		}
		if t.Plan != r.Plan {
			if current != b.Previous || (t.Step != 0 && t.Step != 3) {
				return kernel.ErrConflict
			}
			k, e := a.keys(ctx, tx, p)
			if e != nil {
				return e
			}
			if k.Current != f.CurrentKey || k.Anchor != a.KeyHash || k.Phase != "single" {
				return kernel.ErrConflict
			}
			t = Transition{Version: b.Version, Plan: r.Plan, Predecessor: b.Previous}
		}
		if err := liveReplica(ctx, tx, p, r, a.ID); err != nil {
			return err
		}
		if proof != nil {
			if !f.verifies(t, r, *proof) {
				return ErrDenied
			}
			if _, err = tx.Exec(ctx, "INSERT INTO wf.trigger_drain(tenant,ns,trigger_id,plan,producer,proof) VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT DO NOTHING", p.Tenant, p.Namespace, a.ID, r.Plan, proof.Producer, proof.Signature); err != nil {
				return err
			}
			return nil
		}

		if t.Step == 3 {
			return nil
		}
		var live int
		if err = tx.QueryRow(ctx, "SELECT count(*) FROM wf.trigger_replica WHERE tenant=$1 AND ns=$2 AND trigger_id=$3 AND plan=$4 AND replica=ANY($5) AND expires_at>clock_timestamp()", p.Tenant, p.Namespace, a.ID, r.Plan, f.Replicas).Scan(&live); err != nil {
			return err
		}
		if live != len(f.Replicas) {
			return nil
		}
		switch t.Step {
		case 0:
			if err = db.installRule(ctx, tx, p, b); err != nil {
				return err
			}
			if err = b.recordAnchor(ctx, tx, p); err != nil {
				return err
			}
			t.Challenge = db.ID()
		case 1:
			var n int
			if err = tx.QueryRow(ctx, "SELECT count(*) FROM wf.trigger_drain WHERE tenant=$1 AND ns=$2 AND trigger_id=$3 AND plan=$4", p.Tenant, p.Namespace, a.ID, r.Plan).Scan(&n); err != nil {
				return err
			}
			if n != len(f.Producers) {
				return nil
			}
			if a.Kind == "jetstream" {
				t.Barrier, err = probe(false)
				if err != nil {
					return err
				}
			}
		case 2:
			if a.Kind == "jetstream" {
				floor, e := probe(true)
				if e != nil {
					return e
				}
				if floor < t.Barrier {
					return nil
				}
			}
		}
		t.Step++
		_, err = tx.Exec(ctx, "INSERT INTO wf.trigger_transition(tenant,ns,trigger_id,version,step,plan,predecessor,challenge,barrier) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)", p.Tenant, p.Namespace, a.ID, t.Version, t.Step, t.Plan, t.Predecessor, t.Challenge, t.Barrier)
		return err
	})
	return t, err
}

func (db Store) CheckReceiver(ctx context.Context, p Principal, d Trigger) error {
	return db.scoped(ctx, p, func(tx pgx.Tx) error { _, e := d.lock(ctx, tx, p); return e })
}

func (db Store) FleetStatus(ctx context.Context, p Principal, id string) (Transition, error) {
	var t Transition
	err := db.scoped(ctx, p, func(tx pgx.Tx) error { var e error; t, e = fleetTransition(ctx, tx, p, id); return e })
	return t, err
}

func liveReplica(ctx context.Context, tx pgx.Tx, p Principal, r Replica, id string) error {
	var ok bool
	e := tx.QueryRow(ctx, "SELECT EXISTS(SELECT FROM wf.trigger_replica WHERE tenant=$1 AND ns=$2 AND trigger_id=$3 AND plan=$4 AND replica=$5 AND boot=$6 AND expires_at>clock_timestamp())", p.Tenant, p.Namespace, id, r.Plan, r.Name, r.Boot).Scan(&ok)
	if e != nil {
		return e
	}
	if !ok {
		return kernel.ErrConflict
	}

	return nil
}

func (f Fleet) verifies(t Transition, r Replica, proof DrainProof) bool {
	key, e := hex.DecodeString(f.Producers[proof.Producer])
	sig, x := hex.DecodeString(proof.Signature)
	return t.Step > 0 && t.Plan == r.Plan && e == nil && x == nil && len(key) == ed25519.PublicKeySize && ed25519.Verify(key, trigger.DrainMessage(r.Plan, t.Challenge, proof.Producer), sig)
}
