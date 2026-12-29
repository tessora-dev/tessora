package transport

import (
	"context"
	"errors"
	"os"
	"testing"

	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/registry"
	"example.com/tessora/internal/store"
	"example.com/tessora/sdk/go/effect"
	"github.com/jackc/pgx/v5"
)

// A lab-only deployment target. Its private connection has its own
// transaction and temporary tables, outside the workflow transaction.
// It models a versioned external API, not an engine node or a live deploy.
const targetProvider = "fixture.promote@1.0.0"

type change struct {
	Environment, From, To string
	Version               int
}

func (m change) action(t *testing.T, deadline int64) effect.Action {
	digest, err := registry.Digest(m)
	check(t, err)
	return effect.Action{Provider: targetProvider, Name: "replace", Digest: digest, Deadline: deadline}
}

type labTarget struct {
	conn      *pgx.Conn
	materials map[string]change
	beforeCAS func()
	calls     int
}

func newLabTarget(t *testing.T) *labTarget {
	c, err := pgx.Connect(t.Context(), os.Getenv("TESSORA_TEST_DATABASE"))
	check(t, err)
	t.Cleanup(func() { c.Close(context.Background()) })
	_, err = c.Exec(t.Context(), `CREATE TEMP TABLE target(env text PRIMARY KEY, artifact text, generation int);
 INSERT INTO target VALUES ('pilot','original',1),('other','original',1);
 CREATE TEMP TABLE facts(id text PRIMARY KEY, fact jsonb NOT NULL)`)
	check(t, err)
	return &labTarget{conn: c, materials: map[string]change{}}
}
func (f *labTarget) Prepare(ctx context.Context, q effect.Request) error {
	m, ok := f.materials[q.Action.Digest]
	d, e := registry.Digest(m)
	if !ok || e != nil || q.Action.Digest != d || q.Action.Name != "replace" || q.Action.Provider != targetProvider {
		return store.ErrEvidence
	}
	if q.Reverse {
		var prior effect.Fact
		err := f.conn.QueryRow(ctx, "SELECT fact FROM facts WHERE id=$1", q.OriginalReceipt).Scan(&prior)
		if err != nil || prior.Outcome != effect.Confirmed || prior.Request.Reverse || prior.Request.Run != q.Run || prior.Request.Plan != q.Plan || prior.Request.Position != q.Position || prior.Request.Tenant != q.Tenant || prior.Request.Namespace != q.Namespace || prior.Receipt != q.OriginalReceipt {
			return store.ErrEvidence
		}
	}
	var current bool
	if err := f.conn.QueryRow(ctx, "SELECT artifact=$2 AND generation=$3 FROM target WHERE env=$1", m.Environment, m.From, m.Version).Scan(&current); err != nil {
		return err
	}
	if !current {
		return kernel.ErrConflict
	}
	return nil
}
func (f *labTarget) Lookup(ctx context.Context, q effect.Request) (effect.Fact, error) {
	var fact effect.Fact
	err := f.conn.QueryRow(ctx, "SELECT fact FROM facts WHERE id=$1", q.Key).Scan(&fact)
	if err == nil && !fact.Matches(q) {
		return effect.Fact{}, store.ErrEvidence
	}
	return fact, err
}
func (f *labTarget) Submit(ctx context.Context, q effect.Request) (effect.Fact, error) {
	f.calls++
	if v, e := f.Lookup(ctx, q); !errors.Is(e, pgx.ErrNoRows) {
		return v, e
	}
	if err := f.Prepare(ctx, q); err != nil {
		return effect.Fact{}, err
	}
	if hook := f.beforeCAS; hook != nil {
		f.beforeCAS = nil
		hook()
	}
	m := f.materials[q.Action.Digest]
	// A rejected compare-and-swap durably consumes this operation key too.
	fact := effect.Fact{Request: q, Receipt: q.Key, Outcome: effect.NotExecuted}
	err := pgx.BeginFunc(ctx, f.conn, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, "UPDATE target SET artifact=$4,generation=generation+1 WHERE env=$1 AND artifact=$2 AND generation=$3", m.Environment, m.From, m.Version, m.To)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 1 {
			fact.Outcome = effect.Confirmed
		}
		_, err = tx.Exec(ctx, "INSERT INTO facts VALUES($1,$2)", q.Key, fact)
		return err
	})
	if err != nil {
		return effect.Fact{}, err
	}
	return fact, nil
}
func (f *labTarget) assert(t *testing.T, artifact string, version, calls int) {
	t.Helper()
	var ok bool
	check(t, f.conn.QueryRow(t.Context(), "SELECT artifact=$1 AND generation=$2 AND EXISTS (SELECT FROM target WHERE env='other' AND artifact='original' AND generation=1) AND (SELECT count(*) FROM facts)=$3 FROM target WHERE env='pilot'", artifact, version, calls).Scan(&ok))
	if !ok || f.calls != calls {
		t.Fatalf("want %s generation %d and %d calls, got %d calls", artifact, version, calls, f.calls)
	}
}

func portablePromotion(t *testing.T) {
	for _, mode := range []string{"artifact", "destination", "generation", "revoke", "rollback", "intervening", "aba", "race"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			l, _, _, p, r := effectLab(t)
			p.Actor = "scheduler"
			f := newLabTarget(t)
			l.db.Effects.Providers[targetProvider] = f
			l.db.Effects.Authorize = store.ApprovedEffect
			plan := steps(l, 2)
			deadline := plan[0].Forward.Deadline
			forward := change{"pilot", "original", "candidate", 1}
			reverse := change{"pilot", "candidate", "original", 2}
			undo := reverse.action(t, deadline)
			plan[0] = effect.Step{Forward: forward.action(t, deadline), Undo: &undo}
			f.materials[plan[0].Forward.Digest] = forward
			f.materials[undo.Digest] = reverse
			// A definitive refusal of the next step requests a reversal.
			plan[1].Forward.Name = "refuse"
			approvePlan(l, p, r.ID, plan)
			if mode == "artifact" || mode == "destination" {
				altered := forward
				if mode == "destination" {
					altered.Environment = "other"
				} else {
					altered.To = "other"
				}
				plan[0].Forward = altered.action(t, deadline)
				f.materials[plan[0].Forward.Digest] = altered
				if _, err := l.db.PrepareEffects(ctx, p, r.ID, plan); err != store.ErrDenied {
					t.Fatal("plan substitution", err)
				}
				l.count("effect_series WHERE ns=$1", 0)
				f.assert(t, "original", 1, 0)
				return
			}
			a, err := l.db.PrepareEffects(ctx, p, r.ID, plan)
			check(t, err)
			if mode == "generation" || mode == "revoke" {
				want := store.ErrDenied
				version := 1
				if mode == "generation" {
					_, err = f.conn.Exec(ctx, "UPDATE target SET generation=2 WHERE env='pilot'")
					check(t, err)
					version = 2
					want = store.ErrEvidence
				} else {
					l.exec("UPDATE wf.effect_approval SET revoked_at=clock_timestamp() WHERE ns=$1")
				}
				if _, err = l.db.AdvanceEffects(ctx, p, r.ID, a.Revision); err != want {
					t.Fatal("stale approval", err)
				}
				l.count("effect_event WHERE ns=$1 AND outcome='RESERVED'", 0)
				f.assert(t, "original", version, 0)
				return
			}
			up, err := l.db.AdvanceEffects(ctx, p, r.ID, a.Revision)
			check(t, err)
			if up.Position != 1 || up.Reverse || up.State != "READY" {
				t.Fatal(up)
			}
			if _, err = l.db.AdvanceEffects(ctx, p, r.ID, a.Revision); err != kernel.ErrConflict {
				t.Fatal("approval replay", err)
			}
			f.assert(t, "candidate", 2, 1)
			down, err := l.db.AdvanceEffects(ctx, p, r.ID, up.Revision)
			check(t, err)
			if !down.Reverse || down.Position != 0 || down.State != "READY" {
				t.Fatal(down)
			}
			intervene := func() {
				tag, e := f.conn.Exec(ctx, "UPDATE target SET artifact='other',generation=3 WHERE env='pilot' AND generation=2")
				check(t, e)
				if tag.RowsAffected() != 1 {
					t.Fatal("missing competing write")
				}
			}
			switch mode {
			case "race":
				f.beforeCAS = intervene
			case "intervening", "aba":
				intervene()
				if mode == "aba" {
					_, err = f.conn.Exec(ctx, "UPDATE target SET artifact='candidate',generation=4 WHERE env='pilot'")
					check(t, err)
				}
			}
			result, err := l.db.AdvanceEffects(ctx, p, r.ID, down.Revision)
			switch mode {
			case "rollback":
				check(t, err)
				if result.State != "REVERSED" {
					t.Fatal(result)
				}
				f.assert(t, "original", 3, 2)
			case "race":
				check(t, err)
				if result.State != "CORRECTION_REQUIRED" {
					t.Fatal(result)
				}
				f.assert(t, "other", 3, 2)
				// Terminal rows store the post-transition cursor. Match the
				// rejected reversal by its reservation, not by that cursor.
				l.count("effect_event WHERE ns=$1 AND outcome='NOT_EXECUTED'", 2)
				l.count(`effect_event e WHERE e.ns=$1 AND e.outcome='NOT_EXECUTED'
 AND e.state='CORRECTION_REQUIRED' AND e.receipt=e.operation_key
 AND EXISTS (SELECT FROM wf.effect_event h WHERE
 (h.tenant,h.ns,h.run_id,h.operation_key)=(e.tenant,e.ns,e.run_id,e.operation_key)
 AND h.outcome='RESERVED' AND h.reverse_step AND h.position=0)`, 1)
				var fact effect.Fact
				check(t, f.conn.QueryRow(ctx, "SELECT fact FROM facts WHERE fact->'Request'->>'Reverse'='true'").Scan(&fact))
				if fact.Outcome != effect.NotExecuted || fact.Receipt != fact.Request.Key {
					t.Fatal("missing negative receipt")
				}
				l.count("effect_event WHERE ns=$1 AND state='CORRECTION_REQUIRED'", 1)
				var match bool
				check(t, l.admin.QueryRow(ctx, "SELECT receipt=$2 FROM wf.effect_event WHERE ns=$1 AND state='CORRECTION_REQUIRED'", l.scope.Namespace, fact.Receipt).Scan(&match))
				if !match {
					t.Fatal("wrong correction receipt")
				}
			default:
				if err != store.ErrEvidence {
					t.Fatal("intervening write bypassed", err)
				}
				v, e := l.db.EffectProgress(ctx, p, r.ID)
				check(t, e)
				if v != down {
					t.Fatal("failed rollback advanced")
				}
				l.count("effect_event WHERE ns=$1 AND reverse_step AND outcome='RESERVED'", 0)
				if mode == "aba" {
					f.assert(t, "candidate", 4, 1)
				} else {
					f.assert(t, "other", 3, 1)
				}
			}
		})
	}
}
