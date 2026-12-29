package m2

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"example.com/tessora/internal/native"
)

// Exercise a provider that accepted the write but cannot confirm it during
// recovery. Its inconclusive response is not a trusted receipt digest.
type inconclusiveProvider struct {
	*isolatedProvider
	cancel context.CancelFunc
	t      *testing.T
}

func (p inconclusiveProvider) submit(ctx context.Context, key string, body []byte) (string, error) {
	receipt, err := p.isolatedProvider.submit(ctx, key, body)
	p.cancel()
	return receipt, err
}

func (p inconclusiveProvider) lookup(ctx context.Context, key, digest string) (string, error) {
	p.lookups++
	deadline, ok := ctx.Deadline()
	if !ok || time.Until(deadline) > 5*time.Second {
		p.t.Fatal("expected bounded lookup")
	}
	// Identifier matches and a digest alone are not provider authentication.
	return native.Digest([]string{key, digest, "unverified"}), nil
}

func (l *lab) inconclusiveEffect(b humanBoundary, g gate, form []byte) {
	t := l.t
	i := effectIntent{h("operation"), h("ambiguous"), g.Target, h("admission"), form}
	p := &isolatedProvider{bin: filepath.Join(t.TempDir(), "provider"), dir: t.TempDir()}
	check(t, exec.CommandContext(l.ctx, "go", "build", "-o", p.bin, "../../examples/keyedprovider").Run())
	trust := p.enroll(t, i)
	logs := vault(t.TempDir())
	ctx, cancel := context.WithCancel(l.ctx)
	defer cancel()
	attempt := func(ctx context.Context, want effectIncident) {
		t.Helper()
		// Restart both the service and its database session on every call.
		s := effects{verifyReceipt: trust.verify,
			store: l.client("case"), human: b, provider: inconclusiveProvider{p, cancel, t},
			permitted: func(v effectIntent) bool { return native.Digest(v) == native.Digest(i) },
			safety:    func() health { return health{Headroom: 1} },
			audit: func(tx *transaction, v effectIntent, action, outcome, evidence string) error {
				c := correlation{h(g.Case), h("run"), h("activation"), v.Operation, h(action), h("trace"), evidence, g.Generation, 1}
				d := auditDecision{c, g.Policy, action, outcome, "authorized", []proofRef{{tx.tenant, tx.ns, v.Admission}}}
				_, err := tx.decision(logs, "effect", d)
				return err
			},
		}

		unconfigured := s
		unconfigured.verifyReceipt = nil
		sends, reads := p.writes, p.lookups
		if r, e := unconfigured.deliver(l.ctx, g, form, 3, i); r != "" || e != denied {
			t.Fatal("missing send verifier", e)
		}
		if sends != p.writes || reads != p.lookups {
			t.Fatal("provider contacted without verifier")
		}
		t.Log("F8 missing receipt verifier denies delivery without provider IO")

		receipt, err := s.deliver(ctx, g, form, 3, i)
		if err != want || receipt != "" {
			t.Fatalf("expected %v, got receipt=%q err=%v", want, receipt, err)
		}
		check(t, s.db.Close(l.ctx))
	}
	attempt(ctx, effectUnknown)
	_, err := os.Stat(filepath.Join(p.dir, i.Key))
	check(t, err)
	attempt(l.ctx, effectManualReview)
	attempt(l.ctx, effectManualReview)
	var durable bool
	check(t, l.run("case", func(tx *transaction) error {
		return tx.row(`select count(*)=4
			and count(*) filter(where operation='effect_intent')=1
			and count(*) filter(where operation='effect_unknown' and response->>'state'='UNKNOWN')=1
			and count(*) filter(where operation='effect_lookup')=1
			and count(*) filter(where operation='effect_incident' and response->>'state'='MANUAL_REVIEW')=1
			from receipts where actor='effect' and target=$1 and command=$2`, i.Key, native.Digest(i)).Scan(&durable)
	}))
	if !durable || p.writes != 1 || p.lookups != 1 {
		t.Fatalf("durable=%t submissions=%d lookups=%d", durable, p.writes, p.lookups)
	}
	l.effectRace(b, g, form, p.bin)
	l.expiredSend(b, g, form, p.bin)
	l.unsentAndLegacy(b, g, form, p.bin)
	l.refusedAdmissions(b, g, form, p.bin)
	t.Logf("ambiguous effect after restart: submissions=%d lookups=%d UNKNOWN then MANUAL_REVIEW", p.writes, p.lookups)
}

type pausedProvider struct {
	*isolatedProvider
	entered, finish chan struct{}
	late            bool
}

func (p pausedProvider) submit(ctx context.Context, key string, body []byte) (string, error) {
	r, err := p.isolatedProvider.submit(ctx, key, body)
	if p.late {
		// Capture the signed response before delaying its delivery. This
		// does not issue a second provider lookup.
		out, e := os.ReadFile(filepath.Join(p.dir, key))
		r, err = string(out), e
	}
	close(p.entered)
	<-p.finish
	return r, err
}

func (l *lab) effectRace(b humanBoundary, g gate, form []byte, bin string) {
	t, ctx := l.t, l.ctx
	i := effectIntent{h("raceop"), h("racekey"), g.Target, h("admission"), form}
	p := pausedProvider{&isolatedProvider{bin: bin, dir: t.TempDir()}, make(chan struct{}), make(chan struct{}), false}
	s := effects{verifyReceipt: p.enroll(t, i).verify, store: l.client("case"), human: b, provider: p, permitted: func(v effectIntent) bool { return native.Digest(v) == native.Digest(i) },
		safety: func() health { return health{Headroom: 1} }, audit: func(*transaction, effectIntent, string, string, string) error { return nil }}
	second := s
	second.store = l.client("case")
	done := make(chan error, 1)
	go func() { _, e := s.deliver(ctx, g, form, 3, i); done <- e }()
	select {
	case <-p.entered:
	case e := <-done:
		t.Fatal("submission stopped", e)
	case <-time.After(10 * time.Second):
		close(p.finish)
		t.Fatal("no submit")
	}
	receipt, err := second.deliver(ctx, g, form, 3, i)
	early := p.lookups
	close(p.finish)
	first := <-done
	t.Logf("F4 first=%v concurrent=%v lookup before return=%d", first, err, early)
	if first != effectUnknown || err != effectInFlight || receipt != "" || early != 0 {
		t.Error("concurrent retry consumed recovery")
	}
	second.store = l.client("case")
	final, e := second.deliver(ctx, g, form, 3, i)
	if e != nil || final == "" || p.writes != 1 || p.lookups != 1 {
		t.Fatal("lost reply recovery", e, p.writes, p.lookups)
	}
}

func (l *lab) expiredSend(b humanBoundary, g gate, form []byte, bin string) {
	t, ctx := l.t, l.ctx
	for _, crash := range []bool{true, false} {
		name := "late"
		if crash {
			name = "crash"
		}
		i := effectIntent{h(name + "op"), h(name + "key"), g.Target, h("admission"), form}
		p := pausedProvider{&isolatedProvider{bin: bin, dir: t.TempDir()}, make(chan struct{}), make(chan struct{}), !crash}
		s := effects{verifyReceipt: p.enroll(t, i).verify, store: l.client("case"), human: b, provider: p, permitted: func(v effectIntent) bool { return native.Digest(v) == native.Digest(i) },
			safety: func() health { return health{Headroom: 1} }, audit: func(*transaction, effectIntent, string, string, string) error { return nil }}
		second := s
		second.store = l.client("case")
		second.recoveryAllowed = func(tx *transaction, v effectIntent) bool {
			return tx.tenant == "company" && tx.ns == "demo" && native.Digest(v) == native.Digest(i)
		}
		if _, e := second.recoverEffect(ctx, i); e != denied {
			t.Fatal("recovery created send authority", e)
		}
		done := make(chan error, 1)
		go func() { _, e := s.deliver(ctx, g, form, 3, i); done <- e }()
		select {
		case <-p.entered:
		case e := <-done:
			t.Fatal("submission stopped", e)
		case <-time.After(10 * time.Second):
			close(p.finish)
			t.Fatal("no submit")
		}
		if crash {
			// Lose the sender's entire disposition transaction after acceptance.
			check(t, s.db.Close(ctx))
			close(p.finish)
			if e := <-done; e == nil {
				t.Fatal("sender unexpectedly committed")
			}
		} else {
			defer func() {
				select {
				case <-p.finish:
				default:
					close(p.finish)
				}
			}()
			second.provider = inconclusiveProvider{p.isolatedProvider, func() {}, t}
		}
		check(t, l.run("case", func(tx *transaction) error {
			return tx.exec(`select pg_sleep(greatest(0,extract(epoch from (response->>'sendUntil')::timestamptz-clock_timestamp())))
			 from receipts where operation='effect_intent' and target=$1`, i.Key)
		}))

		if crash {
			without := second
			without.verifyReceipt = nil
			if p.writes != 1 || p.lookups != 0 {
				t.Fatal("expected existing unconfirmed intent")
			}
			if r, e := without.recoverEffect(ctx, i); e != denied || r != "" || p.lookups != 0 || p.writes != 1 {
				t.Fatal("missing recovery verifier", e)
			}
			t.Log("F8 authorized recovery without verifier denied before lookup")
		}

		ref, e := second.recoverEffect(ctx, i)
		if !crash {
			if e != effectManualReview || ref != "" {
				t.Fatal("expected inconclusive lookup", e)
			}
			close(p.finish)
			check(t, <-done)
		} else {
			check(t, e)
		}
		second.store = l.client("case")
		final, e := second.recoverEffect(ctx, i)
		check(t, e)
		if final == "" || (crash && final != ref) || p.writes != 1 || p.lookups != 1 {
			t.Fatal(name, "incorrect resolution")
		}
		var superseded, resolved bool
		check(t, l.run("case", func(tx *transaction) error {
			return tx.row(`select coalesce(response->>'supersedes'='effect_incident',false),
			 exists(select from receipts r where r.target=p.target and r.command=p.command and r.actor=p.actor
			 and r.operation='effect_resolution' and r.response->>'state'='RESOLVED'
			 and r.response->>'evidence'=p.response->>'evidence')
			 from receipts p where target=$1 and operation='effect_receipt'`, i.Key).Scan(&superseded, &resolved)
		}))
		if superseded == crash || resolved != superseded {
			t.Fatal(name, "unexpected incident precedence")
		}
		t.Logf("F4 %s sends=1 lookups=1 confirmed supersedes=%t", name, superseded)
	}
}

func TestEnrolledEffectReceipt(t *testing.T) {
	p := &isolatedProvider{bin: filepath.Join(t.TempDir(), "provider"), dir: t.TempDir()}
	check(t, exec.CommandContext(t.Context(), "go", "build", "-o", p.bin, "../../examples/keyedprovider").Run())
	i := effectIntent{h("operation"), h("key"), h("target"), h("admission"), []byte(`{"ok":true}`)}
	trust := p.enroll(t, i)
	_, err := p.submit(t.Context(), i.Key, i.Payload)
	if err == nil {
		t.Fatal("expected lost reply")
	}
	raw, err := p.lookup(t.Context(), i.Key, native.Digest(json.RawMessage(i.Payload)))
	check(t, err)
	if trust.verify("company", "demo", i, raw) == "" {
		t.Fatal("signed evidence rejected")
	}
	var r map[string]string
	check(t, json.Unmarshal([]byte(raw), &r))
	delete(r, "Signature")
	unsigned, _ := json.Marshal(r)
	other := new(isolatedProvider).enroll(t, i)
	wrong := i
	wrong.Admission = h("other")
	changed := i
	changed.Payload = []byte(`{}`)
	for name, got := range map[string]string{
		"unsigned":   trust.verify("company", "demo", i, string(unsigned)),
		"digest":     trust.verify("company", "demo", i, h("fake")),
		"key":        other.verify("company", "demo", i, raw),
		"scope":      trust.verify("other", "demo", i, raw),
		"adapter":    (fixtureTrust{"other", trust.public}).verify("company", "demo", i, raw),
		"admission":  trust.verify("company", "demo", wrong, raw),
		"payload":    trust.verify("company", "demo", changed, raw),
		"unenrolled": (fixtureTrust{}).verify("company", "demo", i, raw),
	} {
		if got != "" {
			t.Fatal("accepted", name)
		}
	}
}

func (l *lab) unsentAndLegacy(b humanBoundary, g gate, form []byte, bin string) {
	t, ctx := l.t, l.ctx
	for _, want := range []effectIncident{effectSkipped, effectInFlight} {
		i := effectIntent{h("leaseop"), h(string(want)), g.Target, h("admission"), form}
		p := &isolatedProvider{bin: bin, dir: t.TempDir()}
		s := effects{store: l.client("case"), human: b, provider: p, verifyReceipt: p.enroll(t, i).verify,
			leaseStart: func() time.Time { return time.Unix(0, 0) },
			safety:     func() health { return health{Headroom: 1} },
			permitted:  func(v effectIntent) bool { return native.Digest(v) == native.Digest(i) },
			recoveryAllowed: func(tx *transaction, v effectIntent) bool {
				return tx.tenant == "company" && tx.ns == "demo" && native.Digest(v) == native.Digest(i)
			},
			audit: func(*transaction, effectIntent, string, string, string) error { return nil }}
		if want == effectSkipped {
			if _, err := s.deliver(ctx, g, form, 3, i); err != want {
				t.Fatal("expired before provider call", err)
			}
		} else {
			check(t, l.sql("case", `insert into receipts values('company','demo','effect','effect_intent',$1,$2,$3,$4)`, i.Key, i.Key[7:], native.Digest(i), obj{"evidence": i.Admission}))
		}
		for range 2 {
			s.store = l.client("case")
			if _, err := s.recoverEffect(ctx, i); err != want {
				t.Fatal("recovery", want, err)
			}
		}
		if p.writes+p.lookups != 0 {
			t.Fatal("unexpected provider I/O", want)
		}

		if want == effectInFlight {
			// Wait on the durable grace deadline, not the client clock.
			check(t, l.run("case", func(tx *transaction) error {
				return tx.exec(`select pg_sleep(greatest(0,extract(epoch from (response->>'sendUntil')::timestamptz-clock_timestamp())))
				 from receipts where actor='effect' and operation='effect_grace' and target=$1 and command=$2`, i.Key, native.Digest(i))
			}))
			for range 2 {
				s.store = l.client("case")
				if proof, err := s.recoverEffect(ctx, i); err != effectManualReview || proof != "" || p.lookups != 1 || p.writes != 0 {
					t.Fatal("legacy recovery", err, p.lookups, p.writes)
				}
			}
			var durable bool
			check(t, l.run("case", func(tx *transaction) error {
				return tx.row(`select count(*)=4
				 and count(*) filter(where operation='effect_intent' and not (response ? 'sendUntil'))=1
				 and count(*) filter(where operation='effect_grace' and response ? 'sendUntil')=1
				 and count(*) filter(where operation='effect_lookup')=1
				 and count(*) filter(where operation='effect_incident' and response->>'state'='MANUAL_REVIEW')=1
				 from receipts where actor='effect' and target=$1 and command=$2`, i.Key, native.Digest(i)).Scan(&durable)
			}))
			if !durable {
				t.Fatal("legacy disposition missing")
			}
		}
	}
}

func (l *lab) refusedAdmissions(b humanBoundary, g gate, form []byte, bin string) {
	t := l.t
	i := effectIntent{h("refused operation"), h("refused key"), g.Target, h("admission"), form}
	p := &isolatedProvider{bin: bin, dir: t.TempDir()}
	logs := vault(t.TempDir())
	permit, failAudit := false, true
	var calls atomic.Int32
	var safetyChecks int
	s := effects{store: l.clients["case"], human: b, provider: p, verifyReceipt: p.enroll(t, i).verify,
		permitted: func(v effectIntent) bool { return permit && native.Digest(v) == native.Digest(i) },
		safety:    func() health { safetyChecks++; return health{Headroom: -1} },
		audit: func(tx *transaction, v effectIntent, action, outcome, evidence string) error {
			calls.Add(1)
			reason := "unknown"
			if action == "admit" {
				stage := "service"
				if permit {
					stage = "safety"
				}
				if v.Payload != nil || outcome != "fence" || evidence != native.Digest([]string{native.Digest(i), stage}) {
					t.Error("unexpected admission evidence")
					return conflict
				}
			} else if permit && outcome == "allow" && (action == "send" || action == "reconcile") {
				reason = "authorized"
			} else {
				return conflict
			}
			c := correlation{h(g.Case), h("run"), h("activation"), v.Operation, h(action), h("trace"), evidence, g.Generation, 1}
			d := auditDecision{c, g.Policy, action, outcome, reason, []proofRef{{tx.tenant, tx.ns, v.Admission}}}
			_, err := tx.decision(logs, "effect", d)
			if err == nil && failAudit {
				return corrupt
			}
			return err
		}}
	attempt := func(s effects, want error) {
		t.Helper()
		if proof, err := s.deliver(l.ctx, g, form, 3, i); err != want || proof != "" || p.writes+p.lookups != 0 {
			t.Fatal("refusal", err, p.writes, p.lookups)
		}
	}
	assertRows := func(want int) {
		t.Helper()
		var count int
		check(t, l.run("audit", func(tx *transaction) error {
			return tx.row(`select count(*) from audit where actor='effect' and target=$1 and action='admit' and outcome='fence'`, i.Operation).Scan(&count)
		}))
		if count != want {
			t.Fatal("admission fences", count, "want", want)
		}
		check(t, l.run("case", func(tx *transaction) error {
			return tx.row("select count(*) from receipts where actor='effect' and target=$1", i.Key).Scan(&count)
		}))
		if count != 0 {
			t.Fatal("refusal committed effect receipts")
		}
	}
	foreign := s
	foreign.human.ns = "foreign"
	attempt(foreign, denied)
	foreign.human = b
	foreign.human.tenant = "foreign"
	attempt(foreign, denied)
	if _, err := s.recoverEffect(l.ctx, i); err != denied || calls.Load() != 0 {
		t.Fatal("unauthorized audit", err, calls.Load())
	}
	attempt(s, corrupt)
	assertRows(0)
	failAudit = false
	for range 2 {
		attempt(s, denied)
	}
	assertRows(1)
	if safetyChecks != 0 {
		t.Fatal("health read before permission")
	}
	permit = true
	missing := s
	missing.safety = nil
	missing.recoveryAllowed = func(tx *transaction, v effectIntent) bool {
		return tx.tenant == b.tenant && tx.ns == b.ns && native.Digest(v) == native.Digest(i)
	}
	if proof, err := missing.recoverEffect(l.ctx, i); err != denied || proof != "" || calls.Load() != 3 {
		t.Fatal("recovery without intent", err, calls.Load())
	}
	failAudit = true
	attempt(s, corrupt)
	assertRows(1)
	failAudit = false

	// Independent sessions race to record the first safety fence.
	other := missing
	other.store = l.client("case")
	peer := *p
	other.provider = &peer
	done := make(chan error, 1)
	go func() {
		proof, err := other.deliver(l.ctx, g, form, 3, i)
		if proof != "" || peer.writes+peer.lookups != 0 {
			err = conflict
		}
		done <- err
	}()
	proof, err := missing.deliver(l.ctx, g, form, 3, i)
	if second := <-done; second != denied || err != denied || proof != "" || p.writes+p.lookups != 0 {
		t.Fatal("concurrent missing health", err, second)
	}
	assertRows(2)
	for range 2 {
		attempt(s, denied)
	}
	assertRows(2)
	if safetyChecks != 3 || calls.Load() != 8 {
		t.Fatal("missing checks", safetyChecks, calls.Load())
	}
	s.safety = func() health { return health{Headroom: 1} }
	// The fixture loses the submission reply. Only lookup can confirm it.
	if proof, err := s.deliver(l.ctx, g, form, 3, i); err != effectUnknown || proof != "" || p.writes != 1 || p.lookups != 0 {
		t.Fatal("authorized submission", err, p.writes, p.lookups)
	}
	var confirmed string
	for range 2 {
		proof, err := s.deliver(l.ctx, g, form, 3, i)
		if err != nil || proof == "" || (confirmed != "" && proof != confirmed) || p.writes != 1 || p.lookups != 1 {
			t.Fatal("authorized retry", err, p.writes, p.lookups)
		}
		confirmed = proof
	}
	t.Logf("admission fences=2 submissions=%d lookups=%d", p.writes, p.lookups)
}
