package transport

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"example.com/tessora/examples/reservation"
	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/registry"
	"example.com/tessora/internal/store"
	"example.com/tessora/sdk/go/effect"
	"github.com/jackc/pgx/v5"
	"github.com/nats-io/nats.go/jetstream"
)

// Run a real trusted host in a new process. The fixture worker never
// receives the database login. Keep the admin DSN and signing key here.
type restartSpec struct {
	Now                                      time.Time
	NS, ID, Broker, Directory, Public, Stage string
}

func runHost(t *testing.T, s restartSpec, code int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	exe, err := os.Executable()
	check(t, err)
	data, err := json.Marshal(s)
	check(t, err)
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestPortability$", "-test.timeout=18s")
	cmd.Stdin = bytes.NewReader(data)
	cmd.Env = []string{"PORTABILITY_CHILD=1", "TESSORA_TEST_DATABASE=" + os.Getenv("TESSORA_TEST_DATABASE")}
	if s.Stage == "tool-put" {
		for _, k := range []string{"TESSORA_TEST_S3", "TESSORA_TEST_S3_SECRET"} {
			cmd.Env = append(cmd.Env, k+"="+os.Getenv(k))
		}
	}
	out, err := cmd.CombinedOutput()
	if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != code || (code == 0 && !bytes.Contains(out, []byte("PASS"))) {
		t.Fatalf("host %s expected exit %d, err=%v", s.Stage, code, err)
	}
	t.Logf("host %s pid=%d exit=%d", s.Stage, cmd.Process.Pid, code)
}

func TestPortability(t *testing.T) {
	if os.Getenv("PORTABILITY_CHILD") == "1" {
		var s restartSpec
		check(t, json.NewDecoder(os.Stdin).Decode(&s))
		if s.Stage == "tool-put" || s.Stage == "model-held" || s.Stage == "model-done" {
			modelHost(t, s)
		} else {
			operationHost(t, s)
		}
		return
	}
	if os.Getenv("TESSORA_TEST_DATABASE") == "" {
		t.Skip("requires tests/portability/run.sh")
	}
	for _, cut := range []string{"reserved", "written"} {
		t.Run(cut, func(t *testing.T) { lostResponse(t, cut) })
	}
	t.Run("agent", portableAgent)
	t.Run("promotion", portablePromotion)
}

// Separate invocation journal catches a duplicate Submit even when the
// external service would collapse it to one durable record.
type journalProvider struct {
	reservation.Fixture
	afterWrite bool
	lookups    int
}

func (f *journalProvider) Submit(ctx context.Context, q effect.Request) (effect.Fact, error) {
	file, err := os.OpenFile(filepath.Join(f.Directory, "calls"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return effect.Fact{}, err
	}
	_, err = fmt.Fprintln(file, q.Key)
	if err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err != nil {
		return effect.Fact{}, err
	}
	if closeErr != nil {
		return effect.Fact{}, closeErr
	}
	fact, err := f.Fixture.Submit(ctx, q)
	if err == nil && f.afterWrite && fact.Matches(q) {
		os.Exit(74)
	}
	return fact, err
}
func (f *journalProvider) Lookup(ctx context.Context, q effect.Request) (effect.Fact, error) {
	f.lookups++
	return f.Fixture.Lookup(ctx, q)
}

func approvePlan(l *lab, p store.Principal, run string, plan []effect.Step) {
	l.t.Helper()
	d, err := registry.Digest(plan)
	check(l.t, err)
	l.exec(`INSERT INTO wf.effect_approval(tenant,ns,run_id,login,login_oid,release_digest,plan_digest,expires_at)
 SELECT r.tenant,r.ns,r.id,$3::name,($3::text)::regrole::oid,x.digest,$4,clock_timestamp()+interval '1 hour'
 FROM wf.runs r JOIN wf.releases x ON (r.tenant,r.ns,r.release_id)=(x.tenant,x.ns,x.id)
 WHERE r.tenant='acme' AND r.ns=$1 AND r.id=$2`, run, p.Actor, d)
	l.count("effect_approval WHERE ns=$1 AND revoked_at IS NULL", 1)
}

func operationHost(t *testing.T, s restartSpec) {
	ctx := t.Context()
	b := testBroker(t, "acme", s.Broker)
	c, err := b.JS.Consumer(ctx, "INTENTS", "host")
	check(t, err)
	msg, err := c.Next(jetstream.FetchMaxWait(8 * time.Second))
	check(t, err)
	meta, err := msg.Metadata()
	check(t, err)
	replay := s.Stage == "replacement"
	if meta.Sequence.Stream != 1 || meta.NumDelivered != map[bool]uint64{false: 1, true: 2}[replay] || string(msg.Data()) != s.ID {
		t.Fatal("wrong command or delivery count")
	}
	p := store.Principal{Tenant: "acme", Namespace: s.NS, Actor: "scheduler", Role: "effect-service"}
	f := &journalProvider{Fixture: reservation.Fixture{Directory: s.Directory}, afterWrite: s.Stage == "written"}
	db := b.DB
	db.WorkflowRecovery = true
	db.ReconciliationKey = s.Public
	checks := 0
	db.Effects = &store.EffectRuntime{Providers: map[string]effect.Provider{reservation.Version: f}, Authorize: func(ctx context.Context, tx pgx.Tx, p store.Principal, q effect.Request) error {
		if e := store.ApprovedEffect(ctx, tx, p, q); e != nil {
			return e
		}
		checks++
		if s.Stage == "reserved" && checks == 2 {
			os.Exit(73)
		}
		return nil
	}}
	if !replay {
		_, err = db.AdvanceEffects(ctx, p, s.ID, 1)
		t.Fatal("did not reach cut", err)
	}
	check(t, db.Rebuild(ctx, p))
	a, err := db.EffectProgress(ctx, p, s.ID)
	check(t, err)
	if a.Revision != 2 || a.State != "UNKNOWN_OUTCOME" {
		t.Fatal("lost reservation", a)
	}
	for _, rev := range []int64{1, a.Revision} {
		if _, err = db.AdvanceEffects(ctx, p, s.ID, rev); err != kernel.ErrConflict {
			t.Fatal("re-executed", err)
		}
	}
	check(t, msg.DoubleAck(ctx))
}

func lostResponse(t *testing.T, cut string) {
	ctx := t.Context()
	l, priv, base, p, r := effectLab(t)
	p.Actor = "scheduler"
	f := &journalProvider{Fixture: base.Fixture}
	l.db.Effects.Providers[reservation.Version] = f
	l.db.Effects.Authorize = store.ApprovedEffect
	plan := steps(l, 1)
	approvePlan(l, p, r.ID, plan)
	a, err := l.db.PrepareEffects(ctx, p, r.ID, plan)
	check(t, err)
	if a.Revision != 1 {
		t.Fatal(a)
	}
	url := localNATS(t)
	b := testBroker(t, "acme", url)
	st, err := b.JS.CreateStream(ctx, jetstream.StreamConfig{Name: "INTENTS", Subjects: []string{"intent.test"}})
	check(t, err)
	c, err := st.CreateOrUpdateConsumer(ctx, jetstream.ConsumerConfig{Durable: "host", AckPolicy: jetstream.AckExplicitPolicy, AckWait: 2 * time.Second})
	check(t, err)
	ack, err := b.JS.Publish(ctx, "intent.test", []byte(r.ID))
	check(t, err)
	if ack.Sequence != 1 || ack.Duplicate {
		t.Fatal("bad publish")
	}
	spec := restartSpec{NS: l.scope.Namespace, ID: r.ID, Public: l.db.ReconciliationKey, Broker: url, Directory: f.Directory, Stage: cut}
	runHost(t, spec, map[string]int{"reserved": 73, "written": 74}[cut])
	info, err := c.Info(ctx)
	check(t, err)
	if info.NumAckPending != 1 || info.AckFloor.Stream != 0 {
		t.Fatal("not pending")
	}
	l.exec("UPDATE wf.effect_approval SET revoked_at=clock_timestamp() WHERE ns=$1")
	l.count("effect_approval WHERE ns=$1 AND revoked_at IS NOT NULL", 1)
	spec.Stage = "replacement"
	runHost(t, spec, 0)
	info, err = c.Info(ctx)
	check(t, err)
	if info.NumAckPending != 0 || info.AckFloor.Stream != 1 || info.Delivered.Consumer != 2 {
		t.Fatal("missing replay ACK")
	}
	var op string
	check(t, l.admin.QueryRow(ctx, "SELECT operation_key FROM wf.effect_event WHERE ns=$1 AND outcome='RESERVED'", l.scope.Namespace).Scan(&op))
	l.count("effect_event WHERE ns=$1 AND outcome='RESERVED'", 1)
	l.count("effect_event WHERE ns=$1 AND receipt IS NOT NULL", 0)
	defer func() {
		calls, e := os.ReadFile(filepath.Join(f.Directory, "calls"))
		entries, err := os.ReadDir(f.Directory)
		check(t, err)
		if cut == "reserved" {
			if !errors.Is(e, os.ErrNotExist) || len(entries) != 1 {
				t.Error("unsubmitted operation escaped")
			}
		} else if e != nil || string(calls) != op+"\n" || len(entries) != 2 {
			t.Error("wrong submit or fact count")
		}
	}()
	request := obj{"action": "escalate", "run": r.ID, "revision": 2, "reference": "OPS-34"}
	foreign, _, _, _, _ := effectLab(t)
	foreign.call("ops", effectPath, request, 404)
	l.call("john", effectPath, request, 403)
	esc := l.call("ops", effectPath, request, 200)
	observe := obj{"action": "observe", "run": r.ID, "revision": esc["revision"], "reference": "REC-34", "expires": l.now.Add(time.Minute).Unix()}
	l.call("ops", effectPath, observe, 403)
	l.exec("UPDATE wf.member SET role='buyer' WHERE ns=$1 AND actor='john'")
	l.call("john", effectPath, observe, 401)
	l.fresh("john")
	l.call("john", effectPath, observe, 403)
	if f.lookups != 0 {
		t.Fatal("unauthorized lookup")
	}
	l.exec("UPDATE wf.member SET role='effect-reconciler' WHERE ns=$1 AND actor='john'")
	l.fresh("john")
	state, outcome, lookups := "SETTLED", effect.Confirmed, 2
	if cut == "reserved" {
		l.call("john", effectPath, observe, 409)
		l.count("effect_event WHERE ns=$1 AND receipt IS NOT NULL", 0)
		l.count("effect_event WHERE ns=$1 AND state='ESCALATED'", 1)
		entries, err := os.ReadDir(f.Directory)
		check(t, err)
		if len(entries) != 0 {
			t.Fatal("unknown operation already submitted")
		}
		_, err = l.db.SealEffect(ctx, p, r.ID, int64(esc["revision"].(float64)))
		check(t, err)
		l.count("effect_attestation WHERE ns=$1", 0)
		l.count("audit WHERE ns=$1 AND action='sealEffect'", 1)
		state, outcome, lookups = "STOPPED", effect.NotExecuted, 4
	}
	raw, err := os.ReadFile(filepath.Join(f.Directory, op))
	check(t, err)
	var fact effect.Fact
	check(t, json.Unmarshal(raw, &fact))
	if fact.Request.Run != r.ID || fact.Request.Key != op || fact.Outcome != outcome || fact.Receipt != op {
		t.Fatal("unbound fact")
	}
	l.exec("INSERT INTO wf.reconciliation_record(tenant,ns,reference,run_id,evidence_sha256) VALUES('acme',$1,'REC-34',$2,$3)", r.ID, fact.EvidenceDigest())
	proof := l.call("john", effectPath, observe, 200)["statement"].(string)
	observe["action"] = "reconcile"
	observe["signature"] = hex.EncodeToString(ed25519.Sign(priv, []byte(proof)))
	l.call("john", effectPath, observe, 200)
	l.call("john", effectPath, observe, 409)
	l.count("effect_event WHERE ns=$1 AND receipt IS NOT NULL", 1)
	var correct bool
	check(t, l.admin.QueryRow(ctx, "SELECT state=$2 AND outcome=$3 AND receipt=operation_key AND receipt=$4 FROM wf.effect_event WHERE ns=$1 AND receipt IS NOT NULL", l.scope.Namespace, state, outcome, op).Scan(&correct))
	if !correct {
		t.Fatal("unexpected reconciled receipt")
	}
	l.count("effect_attestation WHERE ns=$1", 1)
	l.exec("UPDATE wf.member SET role='buyer' WHERE ns=$1 AND actor='john'")
	l.call("john", effectPath, observe, 401)
	if f.lookups != lookups {
		t.Fatal("unexpected lookup count", f.lookups)
	}
	if cut == "reserved" {
		t.Log("delivery 2, zero Submit, one seal, one signed negative reconciliation")
		return
	}
	t.Log("lost reply: delivery 2, one Submit, one external fact, one signed reconciliation")
}
