package m2

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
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
	out, err := p.invoke(ctx, "inconclusive", key, digest)
	check(p.t, err)
	return string(out), nil
}

func (l *lab) inconclusiveEffect(b humanBoundary, g gate, form []byte) {
	t := l.t
	i := effectIntent{h("operation"), h("ambiguous"), g.Target, h("admission"), form}
	p := &isolatedProvider{bin: filepath.Join(t.TempDir(), "provider"), dir: t.TempDir()}
	check(t, exec.CommandContext(l.ctx, "go", "build", "-o", p.bin, "../../examples/keyedprovider").Run())
	logs := vault(t.TempDir())
	ctx, cancel := context.WithCancel(l.ctx)
	defer cancel()
	attempt := func(ctx context.Context, want effectIncident) {
		t.Helper()
		// Restart both the service and its database session on every call.
		s := effects{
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
	t.Logf("ambiguous effect after restart: submissions=%d lookups=%d UNKNOWN then MANUAL_REVIEW", p.writes, p.lookups)
}
