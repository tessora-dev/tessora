package transport

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"example.com/tessora/internal/store"
	sdk "example.com/tessora/sdk/go"
	"example.com/tessora/sdk/go/trigger"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestPureHandoff(t *testing.T) {
	if os.Getenv("TESSORA_LOAD") != "checkpoint" {
		t.Skip("dedicated isolated database")
	}
	ctx := t.Context()
	b := testBroker(t, "handoff", localNATS(t))
	_, e := b.Setup(ctx)
	check(t, e)
	l := lab{t: t, scope: b.Service, db: b.DB}
	pub := func(src string) store.Release { v, e := l.publishChild(src); check(t, e); return v }
	leaf, task := pub(immediateChild), pub(undoChild)
	h, op := governedHost(t, b, leaf.ID)
	key, _ := eventKey("")
	receipt := h.submit(t, "archived", key, 200)
	if h.command(t, op, store.TriggerCommand{Action: "archive", Reference: "OPS-21", Before: time.Now().Add(time.Minute), Batch: 2}, 200)["archived"] != float64(1) {
		t.Fatal("missing archive")
	}
	launch := func(id string, input obj) store.Run {
		run, e := b.DB.Start(ctx, b.Service, rand.Text(), id, rand.Text(), input)
		check(t, e)
		return run
	}
	meta, e := b.DB.PutFlowObject(ctx, b.Service, rand.Text(), "text/plain", bytes.Repeat([]byte("z"), 100000))
	check(t, e)
	root := launch(task.ID, obj{"text": "lost"})
	check(t, b.Relay(ctx, nil))
	work, e := b.JS.Consumer(ctx, "WORK", "work-handoff-echo")
	check(t, e)
	m, e := work.Next(jetstream.FetchMaxWait(3 * time.Second))
	check(t, e)
	var f result
	check(t, json.Unmarshal(m.Data(), &f))
	lease, e := b.DB.Claim(ctx, b.Workers["echo"], rand.Text(), f.TaskID, f.DispatchID)
	check(t, e)
	check(t, m.DoubleAck(ctx))
	queued := launch(task.ID, obj{"text": "queued"})
	check(t, b.Relay(ctx, nil))
	undo := pub(`- {id: first, kind: call, deadline: 1h, uses: "release:` + leaf.Digest + `", bind: {input: {text: one}, compensate: "release:` + task.Digest + `"}, edges: {ok: done}}
- {id: done, kind: end, outcome: REJECTED, edges: {}}
`)
	parent := launch(undo.ID, obj{})
	check(t, b.DB.Tick(ctx, b.Service))
	if testSQL(t, b, "SELECT count(*) FROM wf.runs WHERE state='COMPENSATING'") != 1 {
		t.Fatal("not compensating")
	}
	window := pub(strings.Replace(windowFlow(leaf.Digest), "limit: 128, window: 8", "limit: 3, window: 2", 1))
	waiting := launch(window.ID, obj{"items": []any{obj{"text": "one"}, obj{"text": "two"}, obj{"text": "three"}}})
	if waiting.Status != "WAITING" {
		t.Fatal("no durable wait")
	}
	p := b.Service
	p.Role = "recovery"
	p.Actor = p.Role
	dbFor := func(dsn string) store.Store {
		pool, e := pgxpool.New(ctx, dsn)
		check(t, e)
		t.Cleanup(pool.Close)
		return store.Store{Pool: pool, ID: rand.Text}
	}
	t.Run("unconsumed PubAck", func(t *testing.T) {
		other := testBroker(t, "handoff", localNATS(t))
		other.DB = dbFor(strings.Replace(os.Getenv("TESSORA_TEST_DATABASE"), "/postgres?", "/pending_ingress?", 1))
		otherLab := lab{t: t, scope: other.Service, db: other.DB}
		leaf, e := otherLab.publishChild(immediateChild)
		check(t, e)
		d := store.Trigger{ID: "inbound", Version: 1, Kind: "jetstream", Release: leaf.ID, Limit: 1}
		host, e := other.prepareTrigger(ctx, d, eventKey)
		check(t, e)
		addr := d.Address(host.scope)
		raw, hdr, e := addr.Encode(trigger.Event{ID: "held", Input: obj{"text": "event"}}, host.key, time.Now())
		check(t, e)
		ack, e := other.JS.PublishMsg(ctx, &nats.Msg{Subject: addr.Subject(), Data: raw, Header: nats.Header(hdr)})
		check(t, e)
		if ack.Sequence != 1 || testSQL(t, other, "SELECT count(*) FROM wf.trigger_firing") != 0 {
			t.Fatal("bad precondition")
		}
		rec := dbFor(strings.Replace(os.Getenv("TESSORA_TEST_RECOVERY"), "/postgres?", "/pending_ingress?", 1))
		check(t, rec.CheckBinding(ctx, p, "recovery"))
		var single bool
		tx, e := rec.Pool.Begin(ctx)
		check(t, e)
		defer tx.Rollback(ctx)
		_, e = tx.Exec(ctx, "SELECT set_config('wf.tenant',$1,true),set_config('wf.ns',$2,true)", p.Tenant, p.Namespace)
		check(t, e)
		check(t, tx.QueryRow(ctx, "SELECT wf_security.single_cell()").Scan(&single))
		if !single {
			t.Fatal("unbound negative fixture")
		}
		if _, e = rec.PureCheckpoint(ctx, p, "cut", ""); !errors.Is(e, store.ErrEvidence) {
			t.Fatal("unconsumed broker event", e)
		}
		m, e := host.consumer.Next(jetstream.FetchMaxWait(3 * time.Second))
		check(t, e)
		check(t, host.receive(ctx, m))
		if testSQL(t, other, "SELECT count(*) FROM wf.trigger_firing") != 1 {
			t.Fatal("source not available")
		}
	})
	r := dbFor(os.Getenv("TESSORA_TEST_RECOVERY"))
	check(t, r.CheckBinding(ctx, p, "recovery"))
	if _, e = b.DB.PureCheckpoint(ctx, p, "cut", ""); e == nil {
		t.Fatal("scheduler sealed")
	}
	control := dbFor(os.Getenv("TESSORA_TEST_ADMIN"))
	sql := func(q string) { t.Helper(); _, e := control.Pool.Exec(ctx, q); check(t, e) }
	reject := func() {
		t.Helper()
		if _, e := r.PureCheckpoint(ctx, p, "cut", ""); !errors.Is(e, store.ErrEvidence) {
			t.Fatal("seal permitted unsafe source", e)
		}
	}
	// Missing version and unrecognized event pins must fail independently.
	sql("INSERT INTO wf.trigger_cursor(tenant,ns,id,definition) VALUES ('handoff','lab','legacy','test')")
	reject()
	sql("INSERT INTO wf.trigger_version(tenant,ns,trigger_id,version,definition,source_pin) VALUES ('handoff','lab','legacy',0,'test','')")
	reject()
	sql("UPDATE wf.trigger_version SET source_pin=repeat('a',64) WHERE trigger_id='legacy'")
	reject()
	sql("DELETE FROM wf.trigger_version WHERE trigger_id='legacy'")
	sql("DELETE FROM wf.trigger_cursor WHERE id='legacy'")
	sql("INSERT INTO wf_security.binding VALUES ('postgres','postgres'::regrole,'other','lab')")
	reject()
	sql("DELETE FROM wf_security.binding WHERE login='postgres'")
	sql("UPDATE wf.runs SET state='PAUSING',snapshot=jsonb_set(snapshot,'{Status}',to_jsonb('PAUSING'::text)) WHERE id IN (SELECT run_id FROM wf.tasks WHERE state='RUNNING')")
	reject()
	sql("UPDATE wf.runs SET state='RUNNING',snapshot=jsonb_set(snapshot,'{Status}',to_jsonb('RUNNING'::text)) WHERE state='PAUSING'")
	sql("UPDATE wf.tasks SET epoch=3 WHERE state='RUNNING'")
	reject()
	sql("UPDATE wf.tasks SET epoch=1 WHERE state='RUNNING'")
	digest, e := r.PureCheckpoint(ctx, p, "cut", "")
	check(t, e)
	if again, e := r.PureCheckpoint(ctx, p, "cut", ""); e != nil || again != digest {
		t.Fatal("seal receipt lost", e)
	}
	if _, e = r.PureCheckpoint(ctx, p, "cut", digest); e == nil {
		t.Fatal("source resumed")
	}
	if e = b.DB.Rebuild(ctx, b.Service); e == nil {
		t.Fatal("source fence missing")
	}
	cid := os.Getenv("TESSORA_TEST_PG_CONTAINER")
	var dump bytes.Buffer
	backup := exec.CommandContext(ctx, "docker", "exec", cid, "pg_dump", "-U", "postgres", "-Fc", "postgres")
	backup.Stdout = &dump
	check(t, backup.Run())
	fresh := func(name string) (store.Store, store.Store) {
		check(t, exec.CommandContext(ctx, "docker", "exec", cid, "createdb", "-U", "postgres", "-T", "template0", name).Run())
		restore := exec.CommandContext(ctx, "docker", "exec", "-i", cid, "pg_restore", "-U", "postgres", "-e", "-d", name)
		restore.Stdin = bytes.NewReader(dump.Bytes())
		if out, e := restore.CombinedOutput(); e != nil {
			t.Fatalf("restore %v %.280s", e, out)
		}
		return dbFor(strings.Replace(os.Getenv("TESSORA_TEST_RECOVERY"), "/postgres?", "/"+name+"?", 1)), dbFor(strings.Replace(os.Getenv("TESSORA_TEST_ADMIN"), "/postgres?", "/"+name+"?", 1))
	}
	missing, dbMissing := fresh("missing_object")
	_, e = dbMissing.Pool.Exec(ctx, "DELETE FROM wf.flow_object WHERE id=$1", meta["id"])
	check(t, e)
	if _, e = missing.PureCheckpoint(ctx, p, "cut", digest); !errors.Is(e, store.ErrEvidence) {
		t.Fatal("missing object accepted", e)
	}
	bad, admin := fresh("damaged")
	_, e = admin.Pool.Exec(ctx, "UPDATE wf.trigger_archive SET receipt=jsonb_set(receipt,'{revision}','777')")
	check(t, e)
	if _, e = bad.PureCheckpoint(ctx, p, "cut", digest); !errors.Is(e, store.ErrEvidence) {
		t.Fatal("corrupt archive")
	}
	_, e = admin.Pool.Exec(ctx, "DELETE FROM wf.trigger_archive")
	check(t, e)
	if _, e = bad.PureCheckpoint(ctx, p, "cut", digest); !errors.Is(e, store.ErrEvidence) {
		t.Fatal("missing archive")
	}
	clean, owner := fresh("restored")
	check(t, clean.CheckBinding(ctx, p, "recovery"))
	if _, e = clean.PureCheckpoint(ctx, p, "cut", strings.Repeat("0", 64)); e == nil {
		t.Fatal("bad pin")
	}
	_, e = owner.Pool.Exec(ctx, "INSERT INTO wf.effects(tenant,ns,operation_key,task_id,digest,state,provider) SELECT tenant,ns,'unresolved',id,'example','UNKNOWN_OUTCOME','fixture' FROM wf.tasks LIMIT 1")
	check(t, e)
	if _, e = clean.PureCheckpoint(ctx, p, "cut", digest); !errors.Is(e, store.ErrEvidence) {
		t.Fatal("unresolved write")
	}
	// Discard the whole negative copy. Never unlock a cell by removing evidence.
	dest, _ := fresh("successor")
	check(t, dest.CheckBinding(ctx, p, "recovery"))
	_, e = dest.PureCheckpoint(ctx, p, "cut", digest)
	check(t, e)
	if _, e = dest.PureCheckpoint(ctx, p, "cut", digest); e == nil {
		t.Fatal("double activation")
	}
	freshBroker := testBroker(t, "handoff", localNATS(t))
	freshBroker.DB = dbFor(strings.Replace(os.Getenv("TESSORA_TEST_DATABASE"), "/postgres?", "/successor?", 1))
	b = freshBroker
	if testSQL(t, b, "SELECT count(*) FROM wf.auth_session WHERE revoked_at IS NULL") != 0 || testSQL(t, b, "SELECT count(*) FROM wf.grants WHERE revoked_at IS NULL") != 0 {
		t.Fatal("old credentials")
	}
	results, e := b.SetupHost(ctx)
	check(t, e)
	if _, e = b.DB.Renew(ctx, b.Workers["echo"], rand.Text(), f.TaskID, lease.Attempt, lease.Epoch); e == nil {
		t.Fatal("stale lease")
	}
	after, e := b.prepareTrigger(ctx, h.def, rotationFixture)
	check(t, e)
	if receipt != after.submit(t, "archived", key, 200) {
		t.Fatal("lost receipt")
	}
	// Undo is a durable timer. Run the scheduler first to create its child.
	_, e = b.DB.Drain(ctx, b.Service, 16)
	check(t, e)
	if testSQL(t, b, "SELECT count(*) FROM wf.tasks WHERE state='QUEUED'") != 3 {
		t.Fatal("missing restored work")
	}
	api := httptest.NewServer(Handler(b.DB, map[string]store.Principal{"test": b.Workers["echo"]}))
	defer api.Close()
	serveRuntime(t, b)
	worker := sdk.Worker{JS: b.JS, Tenant: p.Tenant, Namespace: "lab", Pool: "echo", API: api.URL, Session: "test", Capacity: &sdk.Capacity{Free: sdk.Resources{CPUMillis: 50, MemoryMiB: 32, Slots: 1}}}
	c, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	stopped := make(chan struct{})
	go func() { defer close(stopped); _ = worker.Run(c) }()
	defer func() { cancel(); <-stopped }()
	for range 3 {
		check(t, b.Relay(c, nil))
	}
	for range 3 {
		m, e := results.Next(jetstream.FetchMaxWait(8 * time.Second))
		check(t, e)
		check(t, b.Receive(c, m))
	}
	_, e = b.DB.Drain(ctx, b.Service, 16)
	check(t, e)
	for id, want := range map[string]string{root.ID: "COMPLETED", queued.ID: "COMPLETED", waiting.ID: "COMPLETED", parent.ID: "REJECTED"} {
		got, e := b.DB.Get(ctx, b.Service, id)
		check(t, e)
		if got.Status != want {
			t.Fatal(id, got.Status, want)
		}
	}
	if testSQL(t, b, "SELECT count(*) FROM wf.outputs") != 3 || testSQL(t, b, "SELECT count(*) FROM wf.history WHERE event_type='COMPENSATION_COMPLETED'") != 1 || testSQL(t, b, "SELECT count(*) FROM wf.trigger_firing") != 1 {
		t.Fatal("duplicated work")
	}
	t.Log("isolated pg_dump/restore + fresh JetStream: archived receipt, in-flight lease, queued task, waiting map and compensation resumed")
}
