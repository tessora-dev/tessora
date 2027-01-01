package transport

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strings"
	"sync"
	"testing"
	"time"

	"example.com/tessora/examples/reservation"
	"example.com/tessora/internal/bpm"
	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/store"
	"example.com/tessora/sdk/go/effect"
	"github.com/jackc/pgx/v5"
)

const effectPath = "registry/effects"

type interrupted struct {
	reservation.Fixture
	mode        string
	afterSubmit func()
	sends       []effect.Request
}

func (f *interrupted) Submit(ctx context.Context, q effect.Request) (effect.Fact, error) {
	f.sends = append(f.sends, q)
	if f.mode == "missing" {
		return effect.Fact{Request: q, Outcome: effect.NotExecuted}, context.DeadlineExceeded
	}
	x, e := f.Fixture.Submit(ctx, q)
	if e == nil && f.afterSubmit != nil {
		f.afterSubmit()
	}
	if f.mode == "lost" {
		return effect.Fact{}, context.DeadlineExceeded
	}
	if f.mode == "mismatch" {
		x.Request.Run = "foreign"
	}
	if f.mode == "refused" {
		x.Outcome = effect.NotExecuted
	}
	return x, e
}

func effectLab(t *testing.T) (*lab, ed25519.PrivateKey, *interrupted, store.Principal, store.Run) {
	t.Helper()
	l, priv := incidentLab(t)
	l.exec("UPDATE wf.member SET role='effect-reconciler' WHERE ns=$1 AND actor='john'")
	session, e := l.db.NewSession(t.Context(), l.scope, "https://test.invalid", "john", l.now.Add(time.Hour))
	check(t, e)
	l.sessions["john"] = session
	f := &interrupted{Fixture: reservation.Fixture{Directory: t.TempDir()}}
	p := l.scope
	p.Role = "effect-service"
	l.db.Effects = &store.EffectRuntime{Providers: map[string]effect.Provider{reservation.Version: f}, Authorize: func(_ context.Context, _ pgx.Tx, svc store.Principal, q effect.Request) error {
		if p != svc || q.Tenant != p.Tenant || q.Namespace != p.Namespace || q.Plan == "" || q.Release == "" {
			return store.ErrDenied
		}
		return nil
	}}
	l.api = AccessHandler(l.db, l.scope, nil)
	r := l.startFlow(immediateChild, obj{"text": "approved"})
	return l, priv, f, p, r
}

func steps(l *lab, n int) []effect.Step {
	a := effect.Action{Provider: reservation.Version, Name: "reserve", Digest: strings.Repeat("a", 64), Deadline: l.now.Add(time.Hour).Unix()}
	undo := a
	undo.Name = "release"
	undo.Digest = strings.Repeat("b", 64)
	var plan []effect.Step
	for range n {
		plan = append(plan, effect.Step{Forward: a, Undo: &undo})
	}
	return plan
}

func TestEffectSeries(t *testing.T) {
	for _, mode := range []string{"all", "reverse", "irreversible", "expired", "denied", "collision", "parallel"} {
		t.Run(mode, func(t *testing.T) {
			l, _, f, p, r := effectLab(t)
			ctx := t.Context()
			plan := steps(l, 3)
			if mode == "expired" {
				plan[0].Forward.Deadline = l.now.Add(time.Second).Unix()
			}
			if mode == "reverse" || mode == "irreversible" {
				plan[2].Forward.Name = "refuse"
			}
			if mode == "irreversible" {
				plan[1].Undo = nil
			}
			a, e := l.db.PrepareEffects(ctx, p, r.ID, plan)
			check(t, e)
			again, e := l.db.PrepareEffects(ctx, p, r.ID, plan)
			check(t, e)
			if a != again || a.State != "READY" || a.Revision != 1 {
				t.Fatal(a, again)
			}
			other := steps(l, 1)
			if _, err := l.db.PrepareEffects(ctx, p, r.ID, other); err != store.ErrReused {
				t.Fatal(err)
			}
			wrong := p
			wrong.Pool = "echo"
			if _, err := l.db.AdvanceEffects(ctx, wrong, r.ID, 1); err != store.ErrDenied {
				t.Fatal(err)
			}
			if mode == "collision" {
				root := l.startFlow(immediateChild, obj{"text": "second"})
				l.exec("UPDATE wf.runs SET business_key=(SELECT business_key FROM wf.runs WHERE ns=$1 AND id=$2) WHERE ns=$1 AND id=$3", r.ID, root.ID)
				if _, err := l.db.PrepareEffects(ctx, p, root.ID, other); err != store.ErrReused {
					t.Fatal(err)
				}
				return
			}
			if mode == "parallel" {
				var wg sync.WaitGroup
				errs := make([]error, 5)
				for k := range errs {
					wg.Add(1)
					go func() { defer wg.Done(); _, errs[k] = l.db.AdvanceEffects(ctx, p, r.ID, 1) }()
				}
				wg.Wait()
				good := 0
				for _, e := range errs {
					if e == nil {
						good++
					} else if e != kernel.ErrConflict {
						t.Fatal(e)
					}
				}
				if good != 1 || len(f.sends) != 1 {
					t.Fatal(good, len(f.sends))
				}
				return
			}
			if mode == "expired" {
				l.now = l.now.Add(time.Second)
			}
			if mode == "denied" {
				checks := 0
				l.db.Effects.Authorize = func(context.Context, pgx.Tx, store.Principal, effect.Request) error {
					checks++
					if checks == 2 {
						return store.ErrDenied
					}
					return nil
				}
				if _, err := l.db.AdvanceEffects(ctx, p, r.ID, 1); err != store.ErrDenied || len(f.sends) != 0 {
					t.Fatal(err)
				}
				return
			}
			for j := 0; j < 6 && a.State == "READY"; j++ {
				a, e = l.db.AdvanceEffects(ctx, p, r.ID, a.Revision)
				check(t, e)
			}
			switch mode {
			case "reverse":
				if a.State != "REVERSED" || len(f.sends) != 5 {
					t.Fatal(a, len(f.sends))
				}
				for k, v := range []int{1, 0} {
					q := f.sends[3+k]
					if !q.Reverse || q.Position != v || q.OriginalReceipt != f.sends[v].Key || q.Key == f.sends[v].Key {
						t.Fatal(q)
					}
				}
			case "expired", "irreversible":
				if a.State != "CORRECTION_REQUIRED" || mode == "expired" && len(f.sends) != 0 || mode == "irreversible" && len(f.sends) != 3 {
					t.Fatal(a)
				}
				l.call("ops", effectPath, obj{"action": "escalate", "run": r.ID, "revision": a.Revision, "reference": "OPS-4"}, 200)
				l.count("workflow_referral WHERE ns=$1", 1)
			default:
				if a.State != "SETTLED" || len(f.sends) != 3 {
					t.Fatal(a)
				}
			}
			if _, err := l.db.AdvanceEffects(ctx, p, r.ID, a.Revision); err != kernel.ErrConflict {
				t.Fatal(err)
			}
			l.count("history WHERE ns=$1 AND event_type='RUN_COMPLETED'", 1)
			l.count("effect_event WHERE ns=$1 AND outcome='RESERVED'", len(f.sends))
		})
	}
}

func TestEffectObservation(t *testing.T) {
	for _, mode := range []string{"lost", "missing", "mismatch", "refused", "lost-undo", "revoked", "changed", "replay"} {
		t.Run(mode, func(t *testing.T) {
			l, priv, f, p, r := effectLab(t)
			ctx := t.Context()
			plan := steps(l, 1)
			if mode == "lost-undo" {
				plan = steps(l, 3)
				plan[2].Forward.Name = "refuse"
			}
			a, e := l.db.PrepareEffects(ctx, p, r.ID, plan)
			check(t, e)
			if mode == "lost-undo" {
				for range 3 {
					a, e = l.db.AdvanceEffects(ctx, p, r.ID, a.Revision)
					check(t, e)
				}
				if !a.Reverse || a.Position != 1 {
					t.Fatal(a)
				}
			}
			f.mode = mode
			if mode == "lost-undo" || mode == "revoked" || mode == "changed" || mode == "replay" {
				f.mode = "lost"
			}
			a, e = l.db.AdvanceEffects(ctx, p, r.ID, a.Revision)
			check(t, e)
			if a.State != "UNKNOWN_OUTCOME" {
				t.Fatal(a)
			}
			n := len(f.sends)
			if n != 1 && mode != "lost-undo" || mode == "lost-undo" && n != 4 {
				t.Fatal(n)
			}
			// Reopen the provider using only its durable directory.
			reopened := &interrupted{Fixture: reservation.Fixture{Directory: f.Directory}}
			l.db.Effects.Providers[reservation.Version] = reopened
			check(t, l.db.Rebuild(ctx, l.scope))
			check(t, l.db.Tick(ctx, l.scope))
			progress, e := l.db.EffectProgress(ctx, p, r.ID)
			check(t, e)
			if progress != a {
				t.Fatal(progress)
			}
			if _, e = l.db.AdvanceEffects(ctx, p, r.ID, a.Revision); e != kernel.ErrConflict {
				t.Fatal(e)
			}
			l.call("peter", effectPath, obj{"action": "list"}, 403)
			l.call("bob", effectPath, obj{"action": "inspect", "run": r.ID}, 403)
			if len(l.call("ops", effectPath, obj{"action": "list"}, 200)["items"].([]any)) != 1 {
				t.Fatal("missing escalation")
			}
			request := obj{"action": "escalate", "run": r.ID, "revision": a.Revision, "reference": "OPS-14"}
			l.call("john", effectPath, request, 403)
			foreign, _, _, _, _ := effectLab(t)
			foreign.call("ops", effectPath, request, 404)
			escalated := l.call("ops", effectPath, request, 200)
			l.call("ops", effectPath, request, 409)
			l.count("workflow_referral WHERE ns=$1", 1)
			l.count("outbox WHERE ns=$1 AND envelope->>'kind'='EFFECT_REVIEW'", 1)
			observe := obj{"action": "observe", "run": r.ID, "revision": escalated["revision"], "reference": "REC-14", "expires": l.now.Add(time.Minute).Unix()}
			l.call("ops", effectPath, observe, 403)
			if mode == "missing" {
				l.call("john", effectPath, observe, 409)
				if len(reopened.sends) > 0 {
					t.Fatal("reissued")
				}
				l.count("effect_event WHERE ns=$1 AND receipt IS NOT NULL", 0)
				return
			}
			l.call("john", effectPath, observe, 403)
			fact, e := reopened.Lookup(ctx, f.sends[n-1])
			check(t, e)
			l.exec("INSERT INTO wf.reconciliation_record(tenant,ns,reference,run_id,evidence_sha256) VALUES('acme',$1,'REC-14',$2,$3)", r.ID, fact.EvidenceDigest())
			proof := l.call("john", effectPath, observe, 200)["statement"].(string)
			observe["signature"] = hex.EncodeToString(ed25519.Sign(priv, []byte(proof)))
			observe["action"] = "reconcile"
			fake := maps.Clone(observe)
			fake["receipt"] = "fake"
			l.call("john", effectPath, fake, 422)
			fake = maps.Clone(observe)
			fake["signature"] = strings.Repeat("0", 128)
			l.call("john", effectPath, fake, 403)
			if mode == "revoked" || mode == "changed" {
				if mode == "revoked" {
					l.exec("UPDATE wf.reconciliation_record SET revoked_at=now() WHERE ns=$1")
				} else {
					observe["expires"] = l.now.Add(2 * time.Minute).Unix()
				}
				l.call("john", effectPath, observe, 403)
				l.count("effect_attestation WHERE ns=$1", 0)
				return
			}
			if mode == "replay" {
				b, _ := json.Marshal(observe)
				var c bpm.EffectCommand
				check(t, json.Unmarshal(b, &c))
				cred := store.Credentials{Token: l.sessions["john"].Token}
				for range 2 {
					_, e = bpm.ReviewEffects(ctx, l.db, l.scope, cred, "once", c)
					check(t, e)
				}
				const denied = "audit WHERE ns=$1 AND action='reviewEffects' AND outcome='deny'"
				l.count(denied, 7)
				c.Expires++
				if _, e = bpm.ReviewEffects(ctx, l.db, l.scope, cred, "once", c); !errors.Is(e, store.ErrReused) {
					t.Fatal(e)
				}
				l.count(denied, 8)
			} else {
				l.call("john", effectPath, observe, 200)
			}
			l.call("john", effectPath, observe, 409)
			if len(reopened.sends) != 0 {
				t.Fatal("reissued")
			}
			progress, e = l.db.EffectProgress(ctx, p, r.ID)
			check(t, e)
			if mode == "lost-undo" {
				if progress.State != "READY" || !progress.Reverse || progress.Position != 0 {
					t.Fatal(progress)
				}
				progress, e = l.db.AdvanceEffects(ctx, p, r.ID, progress.Revision)
				check(t, e)
				if progress.State != "REVERSED" || len(reopened.sends) != 1 || reopened.sends[0].Position != 0 {
					t.Fatal(progress)
				}
			} else if progress.State != "SETTLED" {
				t.Fatal(progress)
			}
			l.count("effect_attestation WHERE ns=$1", 1)
			l.count("effect_event WHERE ns=$1 AND outcome='RESERVED'", n+len(reopened.sends))
		})
	}
}

func TestEffectMultiWaiver(t *testing.T) {
	l, key := incidentLab(t)
	leaf, e := l.publishChild(immediateChild)
	check(t, e)
	undo, e := l.publishChild(undoChild)
	check(t, e)
	flow := fmt.Sprintf(`- {id: first, kind: call, deadline: 1h, uses: "release:%[1]s", bind: {input: {text: one}, compensate: "release:%[2]s"}, edges: {ok: second}}
- {id: second, kind: call, deadline: 1h, uses: "release:%[1]s", bind: {input: {text: two}, compensate: "release:%[2]s"}, edges: {ok: finish}}
- {id: finish, kind: end, outcome: REJECTED, edges: {}}
`, leaf.Digest, undo.Digest)
	r := l.startFlow(flow, obj{})
	for range 3 {
		check(t, l.db.Tick(t.Context(), l.scope))
	}
	p, f := l.claimEcho("two")
	f.Status = "unknown"
	f.Payload = obj{}
	check(t, l.db.Apply(t.Context(), p, rand.Text(), f))
	check(t, l.db.Tick(t.Context(), l.scope))
	view := l.call("ops", reviews, obj{"action": "inspect", "run": r.ID}, 200)
	if view["remaining"] != float64(2) {
		t.Fatal(view)
	}
	l.call("ops", reviews, obj{"action": "escalate", "run": r.ID, "revision": view["revision"], "reference": "OPS-11"}, 200)
	var last string
	for k, target := range []string{"second", "first", ""} {
		if k == 1 {
			view := l.call("ops", reviews, obj{"action": "inspect", "run": r.ID}, 200)
			l.call("ops", reviews, obj{"action": "prepare", "run": r.ID, "revision": view["revision"], "reference": "OPS-130", "evidence": fmt.Sprintf("%x", sha256.Sum256([]byte("fixture independent evidence"))), "expires": l.now.Add(time.Minute).Unix()}, 403)
		}
		proposal, digest := l.proofWithReference(key, r.ID, fmt.Sprintf("OPS-%d", 130+k))
		proposed := l.call("ops", reviews, proposal, 200)
		cmd := obj{"action": "approve", "run": r.ID, "proposal": digest, "revision": proposed["revision"]}
		proof := l.call("john", reviews, obj{"action": "inspect", "run": r.ID}, 200)["statement"].(string)
		var data struct{ Action, Target string }
		check(t, json.Unmarshal([]byte(proof), &data))
		if target != "" {
			if data.Action != "waive_top" || last == data.Target {
				t.Fatal(data)
			}
			var node string
			check(t, l.admin.QueryRow(t.Context(), "SELECT node FROM wf.visits WHERE ns=$1 AND run_id=$2 AND id=$3", l.scope.Namespace, r.ID, data.Target).Scan(&node))
			if node != target {
				t.Fatal(node)
			}
			last = data.Target
		} else if data.Action != "close_failed" {
			t.Fatal(data)
		}
		out := l.call("john", reviews, cmd, 200)
		if k < 2 && (out["remaining"] != float64(1-k) || out["status"] != "INCIDENT") {
			t.Fatal(out)
		}
		if k == 2 && out["status"] != "FAILED" {
			t.Fatal(out)
		}
		check(t, l.db.Tick(t.Context(), l.scope))
	}
	l.count("history WHERE ns=$1 AND event_type='COMPENSATION_WAIVED'", 2)
	l.count("history WHERE ns=$1 AND event_type='COMPENSATION_COMPLETED'", 0)
	l.count("attempts WHERE ns=$1 AND disposition='unknown'", 1)
	l.count("outbox WHERE ns=$1 AND subject LIKE 'cmd.%'", 1)
}

func TestEffectCommitLoss(t *testing.T) {
	ctx := t.Context()
	l, _, f, p, r := effectLab(t)
	a, e := l.db.PrepareEffects(ctx, p, r.ID, steps(l, 1))
	check(t, e)
	authorize := l.db.Effects.Authorize
	var pid uint32
	l.db.Effects.Authorize = func(c context.Context, tx pgx.Tx, svc store.Principal, q effect.Request) error {
		pid = tx.Conn().PgConn().PID()
		return authorize(c, tx, svc, q)
	}
	f.afterSubmit = func() {
		// Only the lab session executing this operation. The provider has
		// durably recorded a receipt but SQL cannot commit the outcome.
		var killed bool
		check(t, l.admin.QueryRow(ctx, "SELECT pg_terminate_backend($1,3000)", int(pid)).Scan(&killed))
		if !killed {
			t.Fatal("transaction survived")
		}
	}
	uncertain, err := l.db.AdvanceEffects(ctx, p, r.ID, a.Revision)
	if err == nil || uncertain.State != "UNKNOWN_OUTCOME" || len(f.sends) != 1 {
		t.Fatal(uncertain, err)
	}
	got, err := l.db.EffectProgress(ctx, p, r.ID)
	check(t, err)
	if got != uncertain {
		t.Fatal(got)
	}
	for _, rev := range []int64{a.Revision, got.Revision} {
		if _, err = l.db.AdvanceEffects(ctx, p, r.ID, rev); err != kernel.ErrConflict {
			t.Fatal(err)
		}
	}
	if len(f.sends) != 1 {
		t.Fatal("resubmitted")
	}
	l.count("effect_event WHERE ns=$1 AND outcome='RESERVED'", 1)
	l.count("effect_event WHERE ns=$1 AND receipt IS NOT NULL", 0)
	recovery := p
	recovery.Role = "recovery"
	check(t, l.db.Fence(ctx, recovery, "restore-test"))
	if err = l.db.VerifyLedger(ctx, recovery, "restore-test"); err != store.ErrEvidence {
		t.Fatal(err)
	}
	if _, err = l.db.AdvanceEffects(ctx, p, r.ID, got.Revision); err != store.ErrDenied {
		t.Fatal(err)
	}
}

func TestEffectSeal(t *testing.T) {
	for _, mode := range []string{"withdrawn", "executed", "race"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			l, priv, f, p, r := effectLab(t)
			plan := steps(l, 2)
			a, e := l.db.PrepareEffects(ctx, p, r.ID, plan)
			check(t, e)
			a, e = l.db.AdvanceEffects(ctx, p, r.ID, a.Revision)
			check(t, e)
			var q effect.Request
			authorize := l.db.Effects.Authorize
			checks := 0
			l.db.Effects.Authorize = func(c context.Context, tx pgx.Tx, svc store.Principal, op effect.Request) error {
				checks++
				q = op
				if checks >= 2 && mode != "executed" {
					return store.ErrDenied
				}
				return authorize(c, tx, svc, op)
			}
			f.mode = "lost"
			a, e = l.db.AdvanceEffects(ctx, p, r.ID, a.Revision)
			if a.State != "UNKNOWN_OUTCOME" || (mode == "executed" && (e != nil || len(f.sends) != 2)) || (mode != "executed" && (e != store.ErrDenied || len(f.sends) != 1)) {
				t.Fatal(a, e)
			}
			if _, e = l.db.SealEffect(ctx, p, r.ID, a.Revision); e != store.ErrDenied {
				t.Fatal(e)
			}
			escalated := l.call("ops", effectPath, obj{"action": "escalate", "run": r.ID, "revision": a.Revision, "reference": "OPS-22"}, 200)
			rev := int64(escalated["revision"].(float64))
			var concurrent chan effect.Fact
			if mode == "race" {
				concurrent = make(chan effect.Fact, 1)
				go func() { fact, _ := f.Fixture.Submit(ctx, q); concurrent <- fact }()
			}
			digest, e := l.db.SealEffect(ctx, p, r.ID, rev)
			check(t, e)
			got, e := f.Lookup(ctx, q)
			check(t, e)
			if concurrent != nil && <-concurrent != got {
				t.Fatal("two provider facts")
			}
			if got.EvidenceDigest() != digest || mode == "withdrawn" && got.Outcome != effect.NotExecuted || mode == "executed" && got.Outcome != effect.Confirmed {
				t.Fatal(got)
			}
			// Simulate a delayed independent delivery outside the engine.
			late, e := f.Fixture.Submit(ctx, q)
			check(t, e)
			if late != got {
				t.Fatal("seal replaced")
			}
			l.count("audit WHERE ns=$1 AND action='sealEffect'", 1)
			l.count("effect_attestation WHERE ns=$1", 0)
			l.exec("INSERT INTO wf.reconciliation_record(tenant,ns,reference,run_id,evidence_sha256) VALUES('acme',$1,'REC-22',$2,$3)", r.ID, digest)
			obs := obj{"action": "observe", "run": r.ID, "revision": rev, "reference": "REC-22", "expires": l.now.Add(time.Minute).Unix()}
			proof := l.call("john", effectPath, obs, 200)["statement"].(string)
			obs["action"] = "reconcile"
			obs["signature"] = hex.EncodeToString(ed25519.Sign(priv, []byte(proof)))
			out := l.call("john", effectPath, obs, 200)
			if got.Outcome == effect.Confirmed {
				if out["state"] != "SETTLED" {
					t.Fatal(out)
				}
				return
			}
			if out["state"] != "READY" || out["reverse"] != true || out["position"] != float64(0) {
				t.Fatal(out)
			}
			if _, e = l.db.AdvanceEffects(ctx, p, r.ID, rev+1); e != store.ErrDenied {
				t.Fatal("reversal without approval", e)
			}
			l.db.Effects.Authorize = authorize
			f.mode = ""
			a, e = l.db.AdvanceEffects(ctx, p, r.ID, rev+1)
			check(t, e)
			if a.State != "REVERSED" || len(f.sends) != 2 || !f.sends[1].Reverse {
				t.Fatal(a)
			}
		})
	}
}
