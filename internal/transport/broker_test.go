package transport

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"example.com/tessora/internal/bpm"
	"example.com/tessora/internal/compiler"
	"example.com/tessora/internal/store"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func testBroker(t *testing.T, tenant, url string) Broker {
	pool, err := pgxpool.New(t.Context(), os.Getenv("TESSORA_TEST_DATABASE"))
	check(t, err)
	t.Cleanup(pool.Close)
	var nc *nats.Conn
	for range 100 {
		nc, err = nats.Connect(url, nats.Timeout(time.Second))
		if err == nil {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	check(t, err)
	t.Cleanup(nc.Close)
	js, err := jetstream.New(nc)
	check(t, err)
	b := Broker{JS: js, DB: bpm.Install(store.Store{Pool: pool, ID: rand.Text}), Service: store.Principal{Tenant: tenant, Namespace: "lab", Actor: "scheduler"}, Workers: map[string]store.Principal{}}
	for _, name := range []string{"length", "echo"} {
		b.Workers[name] = store.Principal{Tenant: tenant, Namespace: "lab", Actor: "worker-" + name, Pool: name}
	}
	return b
}

// serveRuntime answers the worker Runtime protocol for b's tenant, as a
// Controller does. An SDK worker reaches its Controller over NATS alone.
func serveRuntime(t *testing.T, b Broker) {
	t.Helper()
	_, err := RuntimeService{NC: b.JS.Conn(), DB: b.DB, Service: b.Service, Workers: b.Workers}.Start(t.Context())
	check(t, err)
}

// serveRuntimeWhile is serveRuntime for a host that answers only while it
// is ready, as cmd/server and cmd/control do.
func serveRuntimeWhile(t *testing.T, b Broker, ready func(context.Context) bool) {
	t.Helper()
	go func() {
		_ = RuntimeService{NC: b.JS.Conn(), DB: b.DB, Service: b.Service, Workers: b.Workers}.Run(t.Context(), ready)
	}()
}

func TestRelayProcess(t *testing.T) {
	if os.Getenv("TESSORA_RELAY_CHILD") != "1" {
		t.Skip("subprocess only")
	}
	b := testBroker(t, os.Getenv("TEST_TENANT"), os.Getenv("TEST_BROKER"))
	check(t, b.Relay(t.Context(), func() { os.Exit(75) }))
}

func testSQL(t *testing.T, b Broker, sql string, args ...any) int {
	t.Helper()
	ctx := t.Context()
	var n int
	check(t, pgx.BeginFunc(ctx, b.DB.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT set_config('wf.tenant',$1,true),set_config('wf.ns','lab',true)", b.Service.Tenant); err != nil {
			return err
		}
		return tx.QueryRow(ctx, sql, args...).Scan(&n)
	}))
	return n
}

func localNATS(t *testing.T) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	check(t, err)
	addr := l.Addr().String()
	check(t, l.Close())
	cmd := exec.Command("nats-server", "-js", "-sd", t.TempDir(), "-a", "127.0.0.1", "-p", strings.Split(addr, ":")[1])
	check(t, cmd.Start())
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	return "nats://" + addr
}

func TestT07ThroughT10(t *testing.T) {
	if os.Getenv("TESSORA_TEST_DATABASE") == "" {
		t.Skip("requires ephemeral PostgreSQL and nats-server")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	tenant := strings.ToLower(rand.Text())
	url := localNATS(t)
	b := testBroker(t, tenant, url)
	_, err := b.Setup(ctx)
	check(t, err)
	src, err := os.ReadFile("../../examples/fork.yaml")
	check(t, err)
	plan, err := compiler.Compile(src)
	check(t, err)
	rel, err := b.DB.Publish(ctx, b.Service, rand.Text(), src, plan.LockDigest())
	check(t, err)
	run, err := b.DB.Start(ctx, b.Service, rand.Text(), rel.ID, "lab-run-1", store.Object{"text": "hello"})
	check(t, err)

	// T07. Kill a separate relay between successful publish and SQL mark.
	child := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestRelayProcess$")
	child.Env = append(os.Environ(), "TESSORA_RELAY_CHILD=1", "TEST_BROKER="+url, "TEST_TENANT="+tenant)
	output, err := child.CombinedOutput()
	if err == nil || child.ProcessState.ExitCode() != 75 {
		t.Fatalf("relay: %s %v", output, err)
	}
	stream, err := b.JS.Stream(ctx, "WORK")
	check(t, err)
	first, err := stream.GetMsg(ctx, 1)
	check(t, err)
	if testSQL(t, b, "SELECT count(*) FROM wf.outbox WHERE id=$1 AND published_at IS NULL AND owner_id IS NOT NULL", first.Header.Get("Nats-Msg-Id")) != 1 {
		t.Fatal("missing lost mark")
	}
	sub, err := b.JS.Conn().SubscribeSync(first.Subject)
	check(t, err)
	time.Sleep(5100 * time.Millisecond)
	for range 2 {
		check(t, b.Relay(ctx, nil))
	}
	resent, err := sub.NextMsg(time.Second)
	check(t, err)
	if resent.Header.Get("Nats-Msg-Id") != first.Header.Get("Nats-Msg-Id") || testSQL(t, b, "SELECT count(*) FROM wf.tasks") != 2 {
		t.Fatal("identity changed")
	}
	claim := func(name string) (result, store.Lease) {
		c, err := b.JS.Consumer(ctx, "WORK", "work-"+tenant+"-"+name)
		check(t, err)
		m, err := c.Next(jetstream.FetchMaxWait(2 * time.Second))
		check(t, err)
		var f result
		check(t, json.Unmarshal(m.Data(), &f))
		l, err := b.DB.Claim(ctx, b.Workers[name], rand.Text(), f.TaskID, f.DispatchID)
		check(t, err)
		check(t, m.DoubleAck(ctx))
		return f, l
	}
	echo, l := claim("echo")
	key := rand.Text()
	f := store.Result{Run: run.ID, Task: echo.TaskID, Dispatch: echo.DispatchID, Attempt: l.Attempt, Epoch: l.Epoch, Status: "success", Payload: store.Object{"text": "hello"}}
	check(t, b.DB.Apply(ctx, b.Workers["echo"], key, f))
	check(t, b.DB.Apply(ctx, b.Workers["echo"], key, f))
	f.Payload["text"] = "changed"
	if !errors.Is(b.DB.Apply(ctx, b.Workers["echo"], key, f), store.ErrReused) || testSQL(t, b, "SELECT count(*) FROM wf.quarantine") != 1 {
		t.Fatal("T08 conflict missing")
	}

	// T09. Destroy both streams, reconnect through a fresh scheduler pool.
	for _, name := range []string{"WORK", "RESULTS"} {
		check(t, b.JS.DeleteStream(ctx, name))
	}
	b = testBroker(t, tenant, url)
	_, err = b.Setup(ctx)
	check(t, err)
	for range 2 {
		check(t, b.Relay(ctx, nil))
	}
	stream, err = b.JS.Stream(ctx, "WORK")
	check(t, err)
	info, err := stream.Info(ctx)
	check(t, err)
	if info.State.Msgs != 1 || testSQL(t, b, "SELECT count(*) FROM wf.outputs WHERE payload->>'text'='hello'") != 1 {
		t.Fatal("wrong recovery set")
	}

	// T10. Advance only the disposable attempt deadline.
	a, old := claim("length")
	worker := b.Workers["length"]
	// A running task has one lease. A second delivery cannot take it.
	if _, err = b.DB.Claim(ctx, worker, rand.Text(), a.TaskID, a.DispatchID); !errors.Is(err, store.ErrStale) {
		t.Fatal("running task claimed again: ", err)
	}
	_, err = b.DB.Renew(ctx, worker, rand.Text(), a.TaskID, old.Attempt, old.Epoch)
	check(t, err)
	testSQL(t, b, `WITH expired AS (UPDATE wf.attempts SET expires_at=now()-interval '1 second' WHERE task_id=$1 RETURNING task_id),
 due AS (UPDATE wf.tasks SET due_at=now()-interval '1 second' WHERE id IN (SELECT task_id FROM expired) RETURNING id) SELECT count(*) FROM due`, a.TaskID)
	// The deadline ends the lease by itself, before any reaper runs.
	late := store.Result{Run: run.ID, Task: a.TaskID, Dispatch: a.DispatchID, Attempt: old.Attempt, Epoch: old.Epoch, Status: "success", Payload: store.Object{"length": 99}}
	if _, err = b.DB.Renew(ctx, worker, rand.Text(), a.TaskID, old.Attempt, old.Epoch); !errors.Is(err, store.ErrStale) {
		t.Fatal("expired lease renewed: ", err)
	}
	if err = b.DB.Apply(ctx, worker, rand.Text(), late); !errors.Is(err, store.ErrStale) {
		t.Fatal("expired lease delivered a result: ", err)
	}
	check(t, b.DB.Expire(ctx, b.Service))
	check(t, b.Relay(ctx, nil))
	// The retry has a new dispatch ID. The first delivery cannot claim it.
	if _, err = b.DB.Claim(ctx, worker, rand.Text(), a.TaskID, a.DispatchID); !errors.Is(err, store.ErrStale) {
		t.Fatal("replaced dispatch claimed: ", err)
	}
	second, current := claim("length")
	if second.TaskID != a.TaskID || second.DispatchID == a.DispatchID || current.Epoch != 2 {
		t.Fatal("incorrect retry identity")
	}
	if _, err = b.DB.Renew(ctx, worker, rand.Text(), a.TaskID, old.Attempt, old.Epoch); !errors.Is(err, store.ErrStale) {
		t.Fatal(err)
	}
	if !errors.Is(b.DB.Apply(ctx, worker, rand.Text(), late), store.ErrStale) {
		t.Fatal("late result accepted")
	}
	// A result counts only on the subject of its own pool. Broker permissions
	// hold a worker to that subject, so the body alone proves nothing.
	forged := rand.Text()
	raw, err := json.Marshal(obj{"id": forged, "kind": "result", "version": 1, "tenant": tenant, "namespace": "lab", "pool": "length", "executionId": run.ID, "taskId": a.TaskID, "dispatchId": second.DispatchID, "attemptId": current.Attempt, "epoch": current.Epoch, "status": "success", "payload": obj{"length": 77}})
	check(t, err)
	_, err = b.JS.Publish(ctx, "evt.v1."+tenant+".echo.result", raw, jetstream.WithMsgID(forged))
	check(t, err)
	results, err := b.JS.Consumer(ctx, "RESULTS", "kernel-"+tenant)
	check(t, err)
	crossed, err := results.Next(jetstream.FetchMaxWait(2 * time.Second))
	check(t, err)
	check(t, b.Receive(ctx, crossed))
	if testSQL(t, b, "SELECT count(*) FROM wf.outputs WHERE payload->>'length'='77'") != 0 {
		t.Fatal("result accepted from the subject of another pool")
	}
	late.Dispatch, late.Attempt, late.Epoch, late.Payload = second.DispatchID, current.Attempt, current.Epoch, store.Object{"length": 5}
	check(t, b.DB.Apply(ctx, worker, rand.Text(), late))
	if testSQL(t, b, "SELECT count(*) FROM wf.outputs WHERE payload->>'length'='5' AND epoch=2") != 1 {
		t.Fatal("winning epoch not recorded")
	}
}

func TestClaimDuringPubAckMarkOutage(t *testing.T) {
	if os.Getenv("TESSORA_TEST_DATABASE") == "" {
		t.Skip("requires ephemeral PostgreSQL and nats-server")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	b := testBroker(t, strings.ToLower(rand.Text()), localNATS(t))
	_, err := b.Setup(ctx)
	check(t, err)
	plan, err := compiler.Child("lab", "lab.echo@1.0.0")
	check(t, err)
	rel, err := b.DB.Publish(ctx, b.Service, rand.Text(), plan.Graph(), plan.LockDigest())
	check(t, err)
	_, err = b.DB.Start(ctx, b.Service, rand.Text(), rel.ID, rand.Text(), store.Object{"text": "hello"})
	check(t, err)
	item, err := b.DB.Take(ctx, b.Service)
	check(t, err)
	sub, err := b.JS.Conn().SubscribeSync(item.Subject)
	check(t, err)
	check(t, b.JS.Conn().Flush())

	// Give the relay a separate pool. Fail its first connection after
	// the worker consumes the actual JetStream message.
	relay := b
	cfg := b.DB.Pool.Config()
	var connects atomic.Int32
	cfg.BeforeConnect = func(context.Context, *pgx.ConnConfig) error {
		if connects.Add(1) == 1 {
			return errors.New("injected database outage")
		}
		return nil
	}
	relay.DB.Pool, err = pgxpool.NewWithConfig(ctx, cfg)
	check(t, err)
	defer relay.DB.Pool.Close()
	check(t, relay.publish(ctx, item, func() {
		consumer, err := b.JS.Consumer(ctx, "WORK", "work-"+b.Service.Tenant+"-echo")
		check(t, err)
		m, err := consumer.Next(jetstream.FetchMaxWait(2 * time.Second))
		check(t, err)
		var f result
		check(t, json.Unmarshal(m.Data(), &f))
		_, err = b.DB.Claim(ctx, b.Workers["echo"], rand.Text(), f.TaskID, f.DispatchID)
		check(t, err)
		check(t, m.DoubleAck(ctx))
	}))
	if connects.Load() < 2 || testSQL(t, b, "SELECT count(*) FROM wf.outbox WHERE id=$1 AND published_at IS NOT NULL AND owner_id IS NULL AND lease_until IS NULL", item.ID) != 1 {
		t.Fatal("missing mark after reconnect")
	}
	check(t, b.JS.Conn().Flush())
	n, _, err := sub.Pending()
	check(t, err)
	if n != 1 {
		t.Fatalf("expected one publish, got %d", n)
	}
	if !errors.Is(b.DB.Published(ctx, b.Service, item), store.ErrStale) {
		t.Fatal("old owner retained authority")
	}
}

// A pre-fence dispatch can still reach JetStream after its namespace closes.
// The stream is evidence of delivery, never authority for a worker lease.
func TestLateDispatchAfterRecoveryFence(t *testing.T) {
	if os.Getenv("TESSORA_TEST_DATABASE") == "" {
		t.Skip("requires ephemeral PostgreSQL and nats-server")
	}
	ctx := t.Context()
	b := testBroker(t, strings.ToLower(rand.Text()), localNATS(t))
	_, err := b.Setup(ctx)
	check(t, err)
	plan, err := compiler.Child("lab", "lab.echo@1.0.0")
	check(t, err)
	rel, err := b.DB.Publish(ctx, b.Service, rand.Text(), plan.Graph(), plan.LockDigest())
	check(t, err)
	_, err = b.DB.Start(ctx, b.Service, rand.Text(), rel.ID, rand.Text(), store.Object{"text": "hello"})
	check(t, err)
	item, err := b.DB.Take(ctx, b.Service)
	check(t, err)
	op := b.Service
	op.Actor, op.Role = "restore", "recovery"
	epoch := rand.Text()
	check(t, b.DB.Fence(ctx, op, epoch))
	// Inject an already in-flight frame on the far side of the fence.
	_, err = b.JS.Publish(ctx, item.Subject, item.Data, jetstream.WithMsgID(item.ID))
	check(t, err)
	consumer, err := b.JS.Consumer(ctx, "WORK", "work-"+b.Service.Tenant+"-echo")
	check(t, err)
	m, err := consumer.Next(jetstream.FetchMaxWait(2 * time.Second))
	check(t, err)
	var f result
	check(t, json.Unmarshal(m.Data(), &f))
	if f.DispatchID != item.ID || f.TaskID == "" {
		t.Fatal("unexpected late dispatch")
	}
	for _, principal := range []store.Principal{b.Service, b.Workers["echo"]} {
		if err := b.ReconcileDispatch(ctx, principal, epoch, m); !errors.Is(err, store.ErrDenied) {
			t.Fatalf("non-recovery role: %v", err)
		}
	}
	foreign := op
	foreign.Namespace = "other"
	if err := b.ReconcileDispatch(ctx, foreign, epoch, m); !errors.Is(err, store.ErrDenied) {
		t.Fatalf("foreign scope: %v", err)
	}
	if err := b.ReconcileDispatch(ctx, op, rand.Text(), m); !errors.Is(err, store.ErrDenied) {
		t.Fatalf("wrong epoch: %v", err)
	}
	meta, err := m.Metadata()
	check(t, err)
	changed := item
	changed.Data = []byte("{}")
	if err := b.DB.ReconcileDispatch(ctx, op, epoch, meta.Sequence.Stream, changed); !errors.Is(err, store.ErrEvidence) {
		t.Fatalf("changed payload: %v", err)
	}
	for range 2 {
		check(t, b.ReconcileDispatch(ctx, op, epoch, m))

		if _, err = b.DB.Claim(ctx, b.Workers["echo"], rand.Text(), f.TaskID, f.DispatchID); !errors.Is(err, store.ErrDenied) {
			t.Fatalf("late claim: %v", err)
		}
		if err = b.DB.Published(ctx, b.Service, item); !errors.Is(err, store.ErrDenied) {
			t.Fatalf("late mark: %v", err)
		}
		check(t, b.DB.Quarantine(ctx, op, epoch))
	}
	if err := b.DB.ReconcileDispatch(ctx, op, epoch, meta.Sequence.Stream+1, item); !errors.Is(err, store.ErrEvidence) {
		t.Fatalf("dispatch on another sequence: %v", err)
	}
	if testSQL(t, b, "SELECT count(*) FROM wf.quarantine WHERE id=$1", item.ID) != 1 {
		t.Fatal("expected one quarantine record")
	}
	if testSQL(t, b, "SELECT count(*) FROM wf.attempts") != 0 || testSQL(t, b, "SELECT count(*) FROM wf.outbox WHERE id=$1 AND published_at IS NULL", item.ID) != 1 {
		t.Fatal("late commit changed fenced work")
	}
}
