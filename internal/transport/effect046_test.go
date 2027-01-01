package transport

import (
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"testing"
	"time"

	"example.com/tessora/examples/reservation"
	"example.com/tessora/internal/bpm"
	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/store"
	"example.com/tessora/sdk/go/effect"
)

// handoff046 is one series whose first external write landed at the provider
// while its reply was lost. Every provider opened after that is kept, so a
// test can prove that none of them was ever asked to send again.
type handoff046 struct {
	t        *testing.T
	l        *lab
	priv     ed25519.PrivateKey
	service  store.Principal
	run      string
	unknown  store.EffectStatus
	sent     effect.Request
	landed   effect.Fact
	reopened []*interrupted
}

func lost046(t *testing.T) *handoff046 {
	t.Helper()
	l, priv, f, p, r := effectLab(t)
	ctx := t.Context()
	a, e := l.db.PrepareEffects(ctx, p, r.ID, steps(l, 2))
	check(t, e)
	f.mode = "lost"
	a, e = l.db.AdvanceEffects(ctx, p, r.ID, a.Revision)
	check(t, e)
	if a.State != "UNKNOWN_OUTCOME" || a.Position != 0 || len(f.sends) != 1 {
		t.Fatal(a, len(f.sends))
	}
	h := &handoff046{t: t, l: l, priv: priv, service: p, run: r.ID, unknown: a, sent: f.sends[0]}
	h.landed, e = f.Lookup(ctx, h.sent)
	check(t, e)
	if h.landed.Outcome != effect.Confirmed || h.landed.Receipt == "" {
		t.Fatal("write did not land: ", h.landed)
	}
	h.reopened = append(h.reopened, f)
	return h
}

// restart replaces the provider with one that knows only its durable
// directory, then runs the same recovery a restarted server runs.
func (h *handoff046) restart() *interrupted {
	h.t.Helper()
	next := &interrupted{Fixture: reservation.Fixture{Directory: h.reopened[0].Directory}}
	h.reopened = append(h.reopened, next)
	h.l.db.Effects.Providers[reservation.Version] = next
	check(h.t, h.l.db.Rebuild(h.t.Context(), h.l.scope))
	check(h.t, h.l.db.Tick(h.t.Context(), h.l.scope))
	return next
}

func (h *handoff046) additionalSends() int {
	n := -1 // exclude the initial Submit, retain all provider instances
	for _, provider := range h.reopened {
		n += len(provider.sends)
	}
	return n
}

// review sends one command under a caller-chosen key, as a client that
// retries does. The reply is decoded from JSON, as the client would see it.
func (h *handoff046) review(user, key string, body obj) (obj, error) {
	h.t.Helper()
	raw, e := json.Marshal(body)
	check(h.t, e)
	var cmd bpm.EffectCommand
	check(h.t, json.Unmarshal(raw, &cmd))
	out, err := bpm.ReviewEffects(h.t.Context(), h.l.db, h.l.scope, store.Credentials{Token: h.l.sessions[user].Token}, key, cmd)
	if err != nil {
		return nil, err
	}
	raw, e = json.Marshal(out)
	check(h.t, e)
	var reply obj
	check(h.t, json.Unmarshal(raw, &reply))
	return reply, nil
}

// census counts every durable row a duplicated command could add.
func (h *handoff046) census() [7]int {
	h.t.Helper()
	var n [7]int
	for i, query := range []string{
		"effect_event WHERE ns=$1",
		"effect_event WHERE ns=$1 AND receipt IS NOT NULL",
		"effect_event WHERE ns=$1 AND outcome='RESERVED'",
		"effect_attestation WHERE ns=$1",
		"workflow_referral WHERE ns=$1",
		"outbox WHERE ns=$1 AND envelope->>'kind'='EFFECT_REVIEW'",
		"inbox WHERE ns=$1 AND disposition ? 'state' AND disposition ? 'position'",
	} {
		check(h.t, h.l.admin.QueryRow(h.t.Context(), "SELECT count(*) FROM wf."+query, h.l.scope.Namespace).Scan(&n[i]))
	}
	return n
}

// lostReply commits a command whose reply never reaches the client, restarts,
// and retries under the same key. The retries must return one identical
// receipt, add no row and send nothing.
func (h *handoff046) lostReply(user, key string, body obj) obj {
	h.t.Helper()
	// Only the test observer keeps this first reply. The retry uses the original command.
	original, err := h.review(user, key, body)
	if err != nil {
		h.t.Fatal("first attempt: ", err)
	}
	h.restart()
	before := h.census()
	first, err := h.review(user, key, body)
	check(h.t, err)
	h.restart()
	second, err := h.review(user, key, body)
	check(h.t, err)
	if !reflect.DeepEqual(original, first) || !reflect.DeepEqual(first, second) {
		h.t.Fatalf("receipt changed between retries: %v then %v", first, second)
	}
	if after := h.census(); after != before {
		h.t.Fatalf("retry added state: %v then %v", before, after)
	}
	if h.additionalSends() != 0 {
		h.t.Fatal("retry sent the external write again")
	}
	return first
}

// refused checks that a command is rejected with the wanted error and that
// the rejection leaves no row behind and sends nothing.
func (h *handoff046) refused(name, user, key string, body obj, want error) {
	h.t.Helper()
	before := h.census()
	beforeSends := h.additionalSends()
	if out, err := h.review(user, key, body); !errors.Is(err, want) {
		h.t.Fatalf("%s: got %v %v, want %v", name, out, err, want)
	}
	if after := h.census(); after != before {
		h.t.Fatalf("%s changed state: %v then %v", name, before, after)
	}
	if h.additionalSends() != beforeSends {
		h.t.Fatalf("%s sent the external write again", name)
	}
}

// escalate hands the unknown outcome to the reconciler and returns the
// signed reconcile command that the reconciler would send next.
func (h *handoff046) escalate() (escalated obj, observe, reconcile obj) {
	h.t.Helper()
	escalate := obj{"action": "escalate", "run": h.run, "revision": h.unknown.Revision, "reference": "OPS-46"}
	escalated = h.lostReply("ops", "escalate-046", escalate)
	h.l.exec("INSERT INTO wf.reconciliation_record(tenant,ns,reference,run_id,evidence_sha256) VALUES('acme',$1,'REC-46',$2,$3)", h.run, h.landed.EvidenceDigest())
	observe = obj{"action": "observe", "run": h.run, "revision": escalated["revision"], "reference": "REC-46", "expires": h.l.now.Add(time.Minute).Unix()}
	seen, err := h.review("john", "observe-046", observe)
	check(h.t, err)
	reconcile = maps.Clone(observe)
	reconcile["action"] = "reconcile"
	reconcile["signature"] = hex.EncodeToString(ed25519.Sign(h.priv, []byte(seen["statement"].(string))))
	return escalated, observe, reconcile
}

func TestEffect046Reconcile(t *testing.T) {
	t.Run("wrong evidence over HTTP", func(t *testing.T) {
		h := lost046(t)
		_, observe, reconcile := h.escalate()
		h.l.call("john", effectPath, observe, 200)
		h.l.exec("UPDATE wf.reconciliation_record SET evidence_sha256=repeat('0',64) WHERE ns=$1 AND reference='REC-46'")
		h.l.call("john", effectPath, observe, 403)
		h.l.call("john", effectPath, reconcile, 403)
		h.l.count("effect_attestation WHERE ns=$1", 0)
		h.l.count("effect_event WHERE ns=$1 AND receipt IS NOT NULL", 0)
		if h.additionalSends() != 0 {
			t.Fatal("unexpected external send")
		}
	})
	t.Run("handoff", func(t *testing.T) {
		h := lost046(t)
		ctx := t.Context()
		l := h.l

		// A restarted service sees the same unknown outcome and may not send.
		h.restart()
		progress, e := l.db.EffectProgress(ctx, h.service, h.run)
		check(t, e)
		if progress != h.unknown {
			t.Fatal(progress)
		}
		for range 2 {
			if _, e = l.db.AdvanceEffects(ctx, h.service, h.run, h.unknown.Revision); e != kernel.ErrConflict {
				t.Fatal("advance over an unknown outcome: ", e)
			}
			h.restart()
		}
		if h.additionalSends() != 0 {
			t.Fatal("restart sent the external write again")
		}

		escalate := obj{"action": "escalate", "run": h.run, "revision": h.unknown.Revision, "reference": "OPS-46"}
		escalated, observe, reconcile := h.escalate()
		if escalated["state"] != "ESCALATED" || escalated["revision"] != float64(h.unknown.Revision+1) {
			t.Fatal(escalated)
		}
		changed := maps.Clone(escalate)
		changed["reference"] = "OPS-47"
		h.refused("escalation key reused for another ticket", "ops", "escalate-046", changed, store.ErrReused)
		h.refused("second escalation under a new key", "ops", "escalate-046b", escalate, kernel.ErrConflict)

		// An observation changes nothing, so a lost reply is simply asked
		// again. The statement to sign must be the same bytes every time.
		before := h.census()
		first, e := h.review("john", "observe-046", observe)
		check(t, e)
		h.restart()
		again, e := h.review("john", "observe-046b", observe)
		check(t, e)
		if statement, ok := first["statement"].(string); !ok || statement == "" || first["statement"] != again["statement"] {
			t.Fatal("statement changed: ", first, again)
		}
		if after := h.census(); after != before || after[3] != 0 {
			t.Fatal("observation wrote state: ", before, after)
		}

		settled := h.lostReply("john", "reconcile-046", reconcile)
		if settled["state"] != "READY" || settled["position"] != float64(1) || settled["reverse"] != false || settled["revision"] != float64(h.unknown.Revision+2) {
			t.Fatal(settled)
		}
		var receipt, reference string
		check(t, l.admin.QueryRow(ctx, "SELECT receipt,reference FROM wf.effect_event WHERE ns=$1 AND receipt IS NOT NULL", l.scope.Namespace).Scan(&receipt, &reference))
		if receipt != h.landed.Receipt || reference != "REC-46" {
			t.Fatal("recorded another receipt: ", receipt, reference)
		}
		if n := h.census(); n[1] != 1 || n[2] != 1 || n[3] != 1 || n[4] != 1 || n[5] != 1 {
			t.Fatal(n)
		}

		later := maps.Clone(reconcile)
		later["expires"] = l.now.Add(2 * time.Minute).Unix()
		h.refused("reconcile key reused with another expiry", "john", "reconcile-046", later, store.ErrReused)
		forged := maps.Clone(reconcile)
		forged["signature"] = hex.EncodeToString(ed25519.Sign(h.priv, []byte("another statement")))
		h.refused("reconcile key reused with another signature", "john", "reconcile-046", forged, store.ErrReused)
		h.refused("second reconcile under a new key", "john", "reconcile-046b", reconcile, kernel.ErrConflict)
		h.refused("stale observation", "john", "observe-046c", observe, kernel.ErrConflict)

		// The series continues with the second step only. The first write
		// keeps the fact it had before any of the retries.
		provider := h.restart()
		done, e := l.db.AdvanceEffects(ctx, h.service, h.run, h.unknown.Revision+2)
		check(t, e)
		if done.State != "SETTLED" || len(provider.sends) != 1 || provider.sends[0].Position != 1 || provider.sends[0].Key == h.sent.Key {
			t.Fatal(done, provider.sends)
		}
		if h.additionalSends() != 1 {
			t.Fatal("expected exactly one additional send for the second step")
		}
		kept, e := provider.Lookup(ctx, h.sent)
		check(t, e)
		if kept != h.landed {
			t.Fatal("first fact replaced: ", kept)
		}
		l.count("effect_event WHERE ns=$1 AND outcome='RESERVED'", 2)
		l.count("effect_attestation WHERE ns=$1", 1)

		// A reconciler removed after the commit does not get the receipt
		// back, even with the key and the exact command that earned it.
		l.exec("UPDATE wf.member SET active=false WHERE ns=$1 AND actor='john'")
		h.refused("retry by a removed reconciler", "john", "reconcile-046", reconcile, store.ErrUnauthenticated)
		l.exec("UPDATE wf.member SET active=false WHERE ns=$1 AND actor='ops'")
		h.refused("retry by a removed operator", "ops", "escalate-046", escalate, store.ErrUnauthenticated)
	})

	// The independent record is withdrawn between the observation and the
	// signed reconcile. Nothing may settle, with or without a retry.
	t.Run("withdrawn record", func(t *testing.T) {
		h := lost046(t)
		l := h.l
		_, observe, reconcile := h.escalate()
		l.exec("UPDATE wf.reconciliation_record SET revoked_at=now() WHERE ns=$1")
		for range 2 {
			h.refused("reconcile on a withdrawn record", "john", "reconcile-046", reconcile, store.ErrDenied)
			h.refused("observe a withdrawn record", "john", "observe-046d", observe, store.ErrDenied)
			h.restart()
		}
		l.count("effect_attestation WHERE ns=$1", 0)
		l.count("effect_event WHERE ns=$1 AND receipt IS NOT NULL", 0)
		progress, e := l.db.EffectProgress(t.Context(), h.service, h.run)
		check(t, e)
		if progress.State != "ESCALATED" || progress.Position != 0 {
			t.Fatal(progress)
		}
		if _, e = l.db.AdvanceEffects(t.Context(), h.service, h.run, progress.Revision); e != kernel.ErrConflict {
			t.Fatal("advance while escalated: ", e)
		}
		if h.additionalSends() != 0 {
			t.Fatal("sent the external write again")
		}
	})
}
