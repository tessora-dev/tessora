package transport

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"example.com/tessora/sdk/go/trigger"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"example.com/tessora/internal/domainpack"
	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/store"
	"example.com/tessora/sdk/go/pack"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go/jetstream"
)

func TestIndependentPack(t *testing.T) {
	if os.Getenv("TESSORA_TEST_DATABASE") == "" {
		t.Skip("requires ephemeral PostgreSQL")
	}
	l := &lab{t: t, scope: store.Principal{Tenant: "acme", Namespace: "n" + strings.ToLower(rand.Text()), Actor: "kernel"}, sessions: map[string]store.Session{}}
	var err error
	l.admin, err = pgxpool.New(t.Context(), os.Getenv("TESSORA_TEST_ADMIN"))
	check(t, err)
	defer l.admin.Close()
	l.db.Pool, err = pgxpool.New(t.Context(), os.Getenv("TESSORA_TEST_DATABASE"))
	check(t, err)
	defer l.db.Pool.Close()
	l.db.ID = rand.Text
	if os.Getenv("TESSORA_TEST_CORE") == "1" {
		var n int
		check(t, l.admin.QueryRow(t.Context(), "SELECT count(*) FROM pg_tables WHERE schemaname='wf' AND tablename IN ('authority','delegation','purchase','purchase_event','bid_access','invitation')").Scan(&n))
		if n != 0 {
			t.Fatal("domain schema present")
		}
		l.exec("INSERT INTO wf_security.binding VALUES ('scheduler','scheduler'::regrole,'acme',$1)")
		check(t, l.db.CheckBinding(t.Context(), l.scope, "scheduler"))
		other := l.scope
		other.Tenant = "other"
		if !errors.Is(l.db.CheckBinding(t.Context(), other, "scheduler"), store.ErrDenied) {
			t.Fatal("wrong tenant binding")
		}
	}
	for actor, role := range map[string]string{"john": "admin", "bob": "designer"} {
		l.exec("INSERT INTO wf.member(tenant,ns,actor,issuer,subject,role,unit) VALUES('acme',$1,$2,'https://test.invalid',$2,$3,'ops')", actor, role)
		l.sessions[actor], err = l.db.NewSession(t.Context(), l.scope, "https://test.invalid", actor, time.Now().Add(time.Hour))
		check(t, err)
	}
	root := filepath.Join(t.TempDir(), "module")
	build := exec.CommandContext(t.Context(), "sh", "tests/independent-pack.sh", root)
	build.Dir = "../.."
	if out, e := build.CombinedOutput(); e != nil {
		t.Fatalf("build: %v %s", e, out)
	}
	raw, e := os.ReadFile(filepath.Join(root, "pack.json"))
	check(t, e)
	c, e := domainpack.FromBundle(raw, pack.Pin(raw))
	check(t, e)
	db, p := l.db, l.scope
	ctx, cancel := context.WithTimeout(t.Context(), 35*time.Second)
	defer cancel()
	db.PackCatalog = c
	db.Pack, e = c.Load("inspection")
	check(t, e)
	check(t, db.AdoptPack(ctx, p))
	graph, e := os.ReadFile("../../examples/inspection/check.yaml")
	check(t, e)
	graph = []byte(strings.Replace(string(graph), "namespace: lab", "namespace: "+p.Namespace, 1))
	plan, e := db.Pack.Compile(graph)
	check(t, e)
	task := "inspection.check@1.0.0"
	pool := db.Pack.Pool(task)
	if pool != "dp_"+plan.Lock()[task] || len(pool) != 67 {
		t.Fatal("pool not bound")
	}
	rel, e := db.Publish(ctx, p, rand.Text(), graph, plan.LockDigest())
	check(t, e)
	if _, e = db.Start(ctx, p, rand.Text(), rel.ID, rand.Text(), obj{"asset": "A", "defect": "yes"}); e == nil {
		t.Fatal("untyped input")
	}
	r, e := db.Start(ctx, p, rand.Text(), rel.ID, rand.Text(), obj{"asset": "A", "defect": true})
	check(t, e)
	stage := func(actor, version string, revision int64) store.Store {
		target := db
		target.Pack, e = c.Load("inspection@" + version)
		check(t, e)
		m := target.Pack.Manifest()
		_, e = db.ManagePacks(ctx, p, store.Credentials{Token: l.sessions[actor].Token}, rand.Text(), store.PackCommand{Action: "stage", Revision: revision, Target: m.Selector, Pin: m.Digest})
		return target
	}
	stage("bob", "1.1.0", 1)
	if e == nil {
		t.Fatal("unauthorized change")
	}
	next := stage("john", "1.1.0", 1)
	check(t, e)
	check(t, next.AdoptPack(ctx, p))
	if db.CheckPack(ctx, p) == nil {
		t.Fatal("old host admitted")
	}
	old := db
	db = next
	admin := p
	admin.Role = "release-admin"
	check(t, db.Retire(ctx, admin, rel.ID, rand.Text()))
	if _, err := db.Start(ctx, p, rand.Text(), rel.ID, rand.Text(), obj{"asset": "A", "defect": true}); err == nil {
		t.Fatal("retirement ignored by active reader")
	}
	stage("john", "2.0.0", 3)
	if e == nil {
		t.Fatal("lost reader")
	}
	deliver := func(t *testing.T, runID, pool, mode string) {
		t.Helper()
		var e error
		token := rand.Text()
		url := packBroker(t, t.TempDir(), pool, token)
		b := testBroker(t, p.Tenant, url)
		var taskID, dispatch string
		check(t, l.admin.QueryRow(ctx, "SELECT id,dispatch_id FROM wf.tasks WHERE ns=$1 AND run_id=$2", p.Namespace, runID).Scan(&taskID, &dispatch))
		b.DB = db
		b.Service = p
		worker := store.Principal{Tenant: p.Tenant, Namespace: p.Namespace, Actor: "inspector", Pool: pool}
		b.Workers = map[string]store.Principal{pool: worker}
		results, e := b.Setup(ctx)
		check(t, e)
		wrong := worker
		wrong.Pool = "echo"
		if _, err := db.Claim(ctx, wrong, rand.Text(), taskID, dispatch); !errors.Is(err, store.ErrHidden) {
			t.Fatal("other pool", err)
		}
		forged := store.Result{Run: runID, Task: taskID, Dispatch: dispatch, Attempt: "bogus", Epoch: 1, Status: "success", Payload: obj{"asset": "A", "hold": false}}
		if err := db.Apply(ctx, worker, rand.Text(), forged); err == nil {
			t.Fatal("accepted unleased output")
		}
		outsider := worker
		outsider.Tenant = "other"
		if _, err := db.Claim(ctx, outsider, rand.Text(), taskID, dispatch); err == nil {
			t.Fatal("other tenant")
		}
		want := kernel.ErrConflict
		if mode == "worker-v11" {
			want = store.ErrDenied
		} // Unknown pool is rejected before the transaction.
		if _, err := old.Claim(ctx, worker, rand.Text(), taskID, dispatch); !errors.Is(err, want) {
			t.Fatal("obsolete claim", err)
		}
		if _, err := old.Renew(ctx, worker, rand.Text(), taskID, "old", 1); !errors.Is(err, want) {
			t.Fatal("obsolete renew", err)
		}
		if err := old.Apply(ctx, worker, rand.Text(), store.Result{Run: runID, Task: taskID}); !errors.Is(err, want) {
			t.Fatal("obsolete apply", err)
		}
		api := httptest.NewServer(Handler(db, map[string]store.Principal{token: worker}))
		defer api.Close()
		serveRuntime(t, b)
		check(t, b.Relay(ctx, nil))
		cmd := exec.CommandContext(ctx, filepath.Join(root, "inspection"), mode)
		cmd.Dir = root
		cmd.Env = []string{"TENANT=" + p.Tenant, "NAMESPACE=" + p.Namespace, "SESSION=" + token, "API=" + api.URL, "BROKER=" + "nats://" + strings.Split(url, "@")[1]}
		cmd.Stderr = os.Stderr
		check(t, cmd.Start())
		defer func() { cmd.Process.Kill(); cmd.Wait() }()
		msg, e := results.Next(jetstream.FetchMaxWait(10 * time.Second))
		check(t, e)
		if msg.Subject() != fmt.Sprintf("evt.v1.%s.%s.result", p.Tenant, pool) {
			t.Fatal("wrong worker")
		}
		check(t, b.Receive(ctx, msg))
		final, e := db.Get(ctx, p, runID)
		check(t, e)
		if final.Status != "COMPLETED" {
			t.Fatal(final)
		}
		var matches bool
		check(t, l.admin.QueryRow(ctx, "SELECT snapshot->'Summary'='{\"asset\":\"A\",\"hold\":true}'::jsonb FROM wf.runs WHERE tenant=$1 AND ns=$2 AND id=$3", p.Tenant, p.Namespace, runID).Scan(&matches))
		if !matches {
			t.Fatal("unexpected result")
		}

	}
	deliver(t, r.ID, pool, "worker")
	graph11 := []byte(strings.ReplaceAll(string(graph), "1.0.0", "1.1.0"))
	v11, e := db.Pack.Compile(graph11)
	check(t, e)
	pool11 := db.Pack.Pool("inspection.check@1.1.0")
	if pool11 == pool || pool11 == "" {
		t.Fatal("upgrade reused old pool")
	}
	rel11, e := db.Publish(ctx, p, rand.Text(), graph11, v11.LockDigest())
	check(t, e)
	r11, e := db.Start(ctx, p, rand.Text(), rel11.ID, rand.Text(), obj{"asset": "A", "defect": true})
	check(t, e)
	stage("john", "1.0.0", 3)
	if e == nil {
		t.Fatal("unsafe rollback")
	}
	deliver(t, r11.ID, pool11, "worker-v11")
	// A separately built worker also receives the custom event through the
	// normal durable outbox and scoped broker. No plugin executes in the host.
	t.Run("custom-trigger", func(t *testing.T) {
		key := make([]byte, 32)
		_, err := rand.Read(key)
		check(t, err)
		d := store.Trigger{ID: "external", Kind: "custom", Release: rel11.ID, Limit: 1}
		mux := http.NewServeMux()
		check(t, (Broker{Service: p, DB: db}).MountTriggers(ctx, mux, []store.Trigger{d}, func(string) ([]byte, error) { return key, nil }))
		api := httptest.NewServer(mux)
		defer api.Close()
		r, err := d.Address(p).Request(ctx, api.URL, trigger.Event{ID: "signal-1", Input: obj{"asset": "A", "defect": true}}, key, time.Now())
		check(t, err)
		resp, err := api.Client().Do(r)
		check(t, err)
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Fatal(resp.Status)
		}
		var started store.Run
		check(t, json.NewDecoder(resp.Body).Decode(&started))
		deliver(t, started.ID, pool11, "worker-v11")
	})
	check(t, db.Retire(ctx, admin, rel11.ID, rand.Text()))
	prev := stage("john", "1.0.0", 3)
	check(t, e)
	check(t, prev.AdoptPack(ctx, p))
	db = prev

	disabled := stage("john", "2.0.0", 5)
	check(t, e)
	check(t, disabled.AdoptPack(ctx, p))
	if _, e = disabled.Pack.Compile(graph); e == nil {
		t.Fatal("disabled pack accepted graph")
	}
	if _, e = disabled.Start(ctx, p, rand.Text(), rel.ID, rand.Text(), obj{"asset": "A", "defect": true}); e == nil {
		t.Fatal("retired start")
	}
}

func packBroker(t *testing.T, dir, pool, token string) string {
	t.Helper()
	l, e := net.Listen("tcp", "127.0.0.1:0")
	check(t, e)
	addr := l.Addr().String()
	check(t, l.Close())
	secret := rand.Text()
	config := fmt.Sprintf(`listen: "%[1]s"
 authorization { users: [
 {user: sched, password: "%[2]s"}
 {user: %[3]s, password: "%[4]s", permissions: {
 publish: ["$JS.API.CONSUMER.INFO.WORK.work-acme-%[3]s","$JS.API.CONSUMER.MSG.NEXT.WORK.work-acme-%[3]s","$JS.ACK.WORK.work-acme-%[3]s.>","evt.v1.acme.%[3]s.result","ts.v1.acme.*.runtime.%[3]s.*.*.rpc.*"]
 subscribe: ["_INBOX.%[3]s.>","ts.v1.acme.*.runtime.%[3]s.*.*.reply.*","ts.v1.acme.*.runtime.%[3]s.desired"]
 }}
 ]}
 `, addr, secret, pool, token)
	file := filepath.Join(dir, "nats.conf")
	check(t, os.WriteFile(file, []byte(config), 0600))
	cmd := exec.Command("nats-server", "-js", "-sd", dir, "-c", file)
	check(t, cmd.Start())
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	return "nats://sched:" + secret + "@" + addr
}
