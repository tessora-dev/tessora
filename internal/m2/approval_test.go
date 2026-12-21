package m2

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"example.com/tessora/examples/research"
	"example.com/tessora/internal/native"
)

type isolatedProvider struct {
	bin, dir        string
	seed            []byte
	binding         string
	writes, lookups int
}

// Only the disposable commit process receives signing material. Enrollment
// and verification are independent of the provider response and lookup.
type fixtureTrust struct {
	adapter string
	public  ed25519.PublicKey
}

func (v fixtureTrust) binding(tenant, ns string, i effectIntent) string {
	return native.Digest([]string{tenant, ns, v.adapter, i.Operation, i.Admission, i.Target})
}

func (p *isolatedProvider) enroll(t *testing.T, i effectIntent) fixtureTrust {
	public, private, err := ed25519.GenerateKey(nil)
	check(t, err)
	trust := fixtureTrust{"keyedprovider", public}
	p.seed, p.binding = private.Seed(), trust.binding("company", "demo", i)
	return trust
}

func (v fixtureTrust) verify(tenant, ns string, i effectIntent, raw string) string {
	var r struct{ Key, Intent, ID, Signature string }
	if len(v.public) != ed25519.PublicKeySize || v.adapter == "" || len(raw) > 2048 || json.Unmarshal([]byte(raw), &r) != nil ||
		r.Key != i.Key || r.Intent != native.Digest(json.RawMessage(i.Payload)) || r.ID == "" || len(r.ID) > 256 {
		return ""
	}
	// This fixture emits one exact JSON record. Reject extra or duplicate fields.
	encoded, _ := json.Marshal(r)
	sig, err := base64.StdEncoding.Strict().DecodeString(r.Signature)
	if !bytes.Equal(bytes.TrimSpace([]byte(raw)), encoded) || err != nil || base64.StdEncoding.EncodeToString(sig) != r.Signature {
		return ""
	}
	msg, _ := json.Marshal([]string{"tessora.fixture.receipt.v1", v.binding(tenant, ns, i), r.Key, r.Intent, r.ID})
	if !ed25519.Verify(v.public, msg, sig) {
		return ""
	}
	return native.Digest(r)
}

func (p *isolatedProvider) invoke(ctx context.Context, action, key, digest string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, p.bin, action, key, digest)
	if action == "commit-signed" {
		cmd.Args = append(cmd.Args, p.binding)
		cmd.Stdin = bytes.NewReader(p.seed)
	}
	cmd.Env = []string{}
	cmd.Dir = p.dir
	return cmd.Output()
}
func (p *isolatedProvider) submit(ctx context.Context, key string, body []byte) (string, error) {
	p.writes++
	_, err := p.invoke(ctx, "commit-signed", key, native.Digest(json.RawMessage(body)))
	return "", err
}
func (p *isolatedProvider) lookup(ctx context.Context, key, digest string) (string, error) {
	p.lookups++
	out, err := p.invoke(ctx, "lookup", key, digest)
	return string(out), err

}

func (l *lab) reviewSend(scenario research.Trial, revision preparation, mail obj, target string, now time.Time, revoked bool, reads int, observation *research.Observation) int {
	t := l.t
	g := gate{revision.Case, "reviewdelivery", "reviewer", target, scenario.Policy, 2, 1, 7}
	check(t, l.sql("case", `update cases set revision=2,version=version+1 where id=$1`, g.Case))
	check(t, l.sql("case", `insert into tasks values('company','demo',$1,$2,'review',2,1,1,$3,$4,'OPEN',$5,$6)`, g.Task, g.Case, g.Target, g.Policy, []seat{{scenario.Reviewer, "", g.Seat, 7}}, now.Add(time.Minute)))
	admission := native.Digest(scenario.Revision.Payload)
	live := func() bool {
		var active bool
		err := l.run("planner", func(tx *transaction) error {
			return tx.row(`select exists(select from tessora_dynamic.runs where admission=$1 and case_id=$2) and not exists(select from tessora_dynamic.revocations where admission=$1)`, admission, g.Case).Scan(&active)
		})
		return err == nil && active
	}
	// The test identity provider supplies a distinct authenticated reviewer.
	a := authority{Issuer: "fixture", Subject: "subject", Actor: scenario.Reviewer, Principal: "human", Tenant: "company", Namespace: "demo", Member: true, Directory: 7, Scope: 1, Policy: 1, MFAActor: scenario.Reviewer, MFAAction: "vote", MFAAt: now.Add(-time.Second), Permissions: map[string]bool{"m2.task_command": true}}
	b := humanBoundary{command: rule{Operation: "task_command", Principal: "human", Permission: "m2.task_command"}, tenant: a.Tenant, ns: a.Namespace, resolve: func(g gate) (authority, bool) { return a, live() }, clock: func() time.Time { return now }, receiptSchema: l.f["contracts/signed-vote-receipt.schema.json"], formSchema: l.f["fixtures/form-data-shape.json"]}
	pub, priv, err := ed25519.GenerateKey(nil)
	check(t, err)
	enc := base64.RawURLEncoding.EncodeToString
	const typ = "tessora-vote-receipt-v1"
	header, err := native.Canonical(obj{"alg": "EdDSA", "kid": "pilot-service", "typ": typ})
	check(t, err)
	b.key, err = native.Canonical(obj{"alg": "EdDSA", "kid": "pilot-service", "typ": typ, "kty": "OKP", "crv": "Ed25519", "x": enc(pub)})
	check(t, err)
	issued := 0
	issueFixtureVote := func(payload obj) ([]byte, error) {
		issued++
		raw, e := native.Canonical(payload)
		if e != nil {
			return nil, e
		}
		sig := ed25519.Sign(priv, []byte(enc(header)+"."+enc(raw)))
		return native.Canonical(obj{"payload": payload, "jws": enc(header) + ".." + enc(sig)})
	}
	form, err := native.Canonical(obj{"reason": "verified", "document": g.Target})
	check(t, err)
	var vote []byte
	act := func(action string, version int64) error {
		return l.run("case", func(tx *transaction) error { return tx.human(b, g, action, version, form, vote) })
	}
	check(t, act("claim", 1))
	revoke := func() {
		check(t, l.run("planner", func(tx *transaction) error {
			if e := tx.lock(false, "m2.scope.barrier"); e != nil {
				return e
			}
			return tx.exec(`insert into tessora_dynamic.revocations(tenant,ns,admission,evidence) values('company','demo',$1,$2)`, admission, h("revoke"))
		}))
	}
	if revoked {
		revoke()
		observation.Record("revoke", "ancestor_revoked")
	}
	payload, err := native.Canonical(mail)
	check(t, err)
	intent := effectIntent{scenario.Operation, scenario.EffectKey(), target, admission, payload}
	provider := &isolatedProvider{bin: filepath.Join(t.TempDir(), "provider"), dir: t.TempDir()}
	check(t, exec.CommandContext(l.ctx, "go", "build", "-o", provider.bin, "../../examples/keyedprovider").Run())
	logs := vault(t.TempDir())
	var event string
	ancestor := h("private-ancestor")
	svc := effects{verifyReceipt: provider.enroll(t, intent).verify, safety: func() health { return health{Headroom: 1} }, store: l.clients["case"], human: b, provider: provider, permitted: func(i effectIntent) bool { return live() && native.Digest(i) == native.Digest(intent) },
		audit: func(tx *transaction, i effectIntent, action, outcome, receipt string) error {
			reason := "authorized"
			if outcome == "fence" {
				reason = "stale"
				if revoked && !live() {
					reason = "revoked"
				}
			}
			c := correlation{h(g.Case), h(revision.Run), revision.Activation, i.Operation, native.Digest([]string{i.Key, action}), native.Digest([]string{a.Tenant, a.Namespace, revision.Run, revision.Activation}), receipt, g.Generation, a.Policy}
			d := auditDecision{c, g.Policy, action, outcome, reason, []proofRef{{a.Tenant, a.Namespace, i.Admission}, {a.Tenant, "private", ancestor}}}
			var e error
			event, e = tx.decision(logs, "effect", d)
			return e
		}}
	send := func(i effectIntent) (string, error) { return svc.deliver(l.ctx, g, form, 3, i) }
	if e := act("vote", 2); e != denied || issued != 0 {
		t.Errorf("vote without signed evidence: issued=%d err=%v", issued, e)
	}
	// Only the isolated reviewer fixture can sign. Present the same evidence
	// again on replay, and issue nothing after the admission is revoked.
	if live() {
		vote, err = issueFixtureVote(votePayload(g, a, form, now.Format(time.RFC3339Nano)))
		check(t, err)
	}
	err = act("vote", 2)
	voteCount := func() int {
		var votes int
		check(t, l.run("case", func(tx *transaction) error {
			return tx.row("select count(*) from votes where task=$1", g.Task).Scan(&votes)
		}))
		return votes
	}
	if revoked {
		if err != denied {
			t.Fatal("stale vote", err)
		}
		_, err = send(intent)
		if err != denied || voteCount() != 0 || issued != 0 || provider.writes+provider.lookups != 0 {
			t.Fatal("revoked delivery", err)
		}
		first := event
		if _, e := send(intent); e != denied || event != first || provider.writes+provider.lookups != 0 {
			t.Fatal("repeated denial", e)
		}
		observation.Record("send", "denied")
		l.explanation(logs, event, admission, ancestor)
		observation.Record("close", "fenced")
		t.Logf("blockedmail operations=%d approvals=%d mail=%d lookups=%d", reads+provider.writes, voteCount(), provider.writes, provider.lookups)
		return provider.writes
	}
	check(t, err)
	observation.Record("approve", "approved")
	check(t, act("vote", 2))
	changed := intent
	changed.Payload = []byte("{}")
	if _, err = send(changed); err != denied {
		t.Fatal("payload substitution", err)
	}
	workingSafety := svc.safety
	svc.safety = func() health { return health{DuplicateEffects: 1} }
	if _, e := send(intent); e != denied || provider.writes != 0 {
		t.Fatal("unsafe scope", e)
	}
	svc.safety = workingSafety
	working := logs
	logs = ""
	if _, e := send(intent); e != denied || provider.writes != 0 {
		t.Fatal("audit fail-open", e)
	}
	logs = working
	if _, err = send(intent); err != effectUnknown {
		t.Fatal("lost response", err)
	}
	var unknown bool
	check(t, l.client("case").with(l.ctx, func(tx *transaction) error {
		return tx.row(`select exists(select from receipts where actor='effect' and operation='effect_unknown'
			and target=$1 and command=$2 and response->>'state'='UNKNOWN')`, intent.Key, native.Digest(intent)).Scan(&unknown)
	}))
	if !unknown {
		t.Fatal("lost reply did not persist UNKNOWN")
	}
	observation.Record("send", "sent")
	observation.Record("lose", "unknown")
	svc.store = l.client("case")
	if os.Getenv("TESSORA_RESEARCH") == "recovery" {
		revoke()
		if _, e := send(intent); e != denied || provider.lookups != 0 {
			t.Fatal("revoked caller", e)
		}
		if _, e := svc.recoverEffect(l.ctx, intent); e != denied {
			t.Fatal("ungranted recovery", e)
		}
		// The separate fixture service grant is scoped to this exact command.
		svc.recoveryAllowed = func(tx *transaction, v effectIntent) bool {
			return tx.tenant == a.Tenant && tx.ns == a.Namespace && native.Digest(v) == native.Digest(intent)
		}
		if _, e := svc.recoverEffect(l.ctx, changed); e != denied {
			t.Fatal("different recovery payload", e)
		}
		proof, e := svc.recoverEffect(l.ctx, intent)
		check(t, e)
		svc.store = l.client("case")
		again, e := svc.recoverEffect(l.ctx, intent)
		check(t, e)
		if _, e = send(intent); e != denied || live() || proof == "" || again != proof || provider.writes != 1 || provider.lookups != 1 {
			t.Fatal("authority after recovery", e)
		}
		t.Logf("F4 revoked after commit, writes=%d lookups=%d recovered, send still denied", provider.writes, provider.lookups)
		return provider.writes
	}
	receipt, err := send(intent)
	check(t, err)
	observation.Record("lookup", "confirmed")
	replay, err := send(intent)
	check(t, err)
	if issued != 1 || receipt == "" || replay != receipt || provider.writes != 1 || provider.lookups != 1 {
		t.Fatal("duplicate or missing write")
	}
	// Replaying the approved command must not add send or reconciliation
	// decisions. Both records bind the same operation to distinct receipts.
	var trace string
	check(t, l.run("audit", func(tx *transaction) error {
		rows, e := tx.Query(tx.ctx, "select action,evidence from audit where target=$1 and action in ('send','reconcile') order by action desc", intent.Operation)
		if e != nil {
			return e
		}
		defer rows.Close()
		for _, exp := range []struct{ action, receipt string }{{"send", native.Digest(intent)}, {"reconcile", receipt}} {
			var action, ref string
			if !rows.Next() {
				return corrupt
			}
			if e := rows.Scan(&action, &ref); e != nil {
				return e
			}
			var d auditDecision
			if logs.get(ref, &d) != nil || !d.valid() || action != exp.action || d.Action != action || d.Correlation.Receipt != exp.receipt || d.Correlation.Operation != intent.Operation {
				return corrupt
			}
			if trace != "" && trace != d.Correlation.Trace {
				return corrupt
			}
			trace = d.Correlation.Trace
		}
		if rows.Next() {
			return conflict
		}
		return rows.Err()
	}))
	t.Log("scoped send and reconciliation trace", trace)
	votes := voteCount()
	if votes != 1 {
		t.Fatal("committed votes", votes)
	}
	t.Logf("approved operations=%d approvals=%d mail=%d lookups=%d target=%s key=%s", reads+provider.writes, votes, provider.writes, provider.lookups, target, intent.Key)
	observation.Record("close", "completed")
	return provider.writes
}
