package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"example.com/tessora/internal/compiler"
	"example.com/tessora/internal/store"
	"example.com/tessora/internal/transport"
	"example.com/tessora/sdk/go/trigger"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

// Exercise the server's launch path with two real principals. Only use
// disposable credentials and the private database from integration.sh.
func TestSchedulerHost(t *testing.T) {
	if os.Getenv("TESSORA_TEST_PG_CONTAINER") == "" {
		t.Skip("requires tests/integration.sh")
	}
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	endpoint, e := url.Parse(os.Getenv("TESSORA_TEST_DATABASE"))
	must(e)
	adminEndpoint, e := url.Parse(os.Getenv("TESSORA_TEST_ADMIN"))
	must(e)
	if endpoint.Hostname() != "127.0.0.1" || adminEndpoint.Host != endpoint.Host || adminEndpoint.Path != "/postgres" || endpoint.Path != "/postgres" {
		t.Fatal("loopback database required")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	tenant := "test" + strings.ToLower(rand.Text()[:10])
	user := "scheduler_" + tenant
	dbPass, brokerPass, primaryPass := rand.Text(), rand.Text(), rand.Text()
	adminEndpoint.Path = "/scheduler_cell"
	endpoint.Path = adminEndpoint.Path
	admin, e := pgxpool.New(ctx, adminEndpoint.String())
	must(e)
	defer admin.Close()
	// Both values are from the test's fixed alphabet. The role belongs to
	// this ephemeral database cluster and disappears with that container.
	_, e = admin.Exec(ctx, "CREATE ROLE "+user+" LOGIN NOSUPERUSER NOBYPASSRLS IN ROLE tessora_runtime PASSWORD '"+dbPass+"'")
	if e != nil {
		t.Fatal("creating isolated secondary role")
	}
	pool, e := pgxpool.New(ctx, endpoint.String())
	must(e)
	defer pool.Close()
	endpoint.User = url.UserPassword(user, dbPass)
	secondary, e := pgxpool.New(ctx, endpoint.String())
	must(e)
	defer secondary.Close()
	ns := strings.ToLower(rand.Text())
	_, e = admin.Exec(ctx, `INSERT INTO wf_security.binding SELECT rolname,oid,CASE WHEN rolname='scheduler' THEN 'acme' ELSE $2 END,$3 FROM pg_roles WHERE rolname IN ('scheduler',$1)`, user, tenant, ns)
	must(e)
	verifyScopes(t, admin, pool, secondary, tenant, ns)
	// A same-name replacement with an unconditional guard must not pass startup.
	db := store.Store{Pool: pool}
	service := store.Principal{Tenant: "acme", Namespace: ns, Actor: "scheduler"}
	must(db.CheckBinding(ctx, service, "scheduler"))
	unbound, e := pgxpool.New(ctx, os.Getenv("TESSORA_TEST_DATABASE"))
	must(e)
	if (store.Store{Pool: unbound}).CheckBinding(ctx, service, "scheduler") == nil {
		t.Fatal("unprotected database accepted")
	}
	unbound.Close()
	if db.CheckBinding(ctx, service, user) != store.ErrDenied {
		t.Fatal("unexpected login")
	}
	_, e = admin.Exec(ctx, "ALTER POLICY login_scope ON wf.history USING (true)")
	must(e)
	if db.CheckBinding(ctx, service, "scheduler") != store.ErrDenied {
		t.Fatal("changed guard accepted")
	}
	ddl, e := os.ReadFile("../../deploy/tenant-isolation.sql")
	must(e)
	conn, e := admin.Acquire(ctx)
	must(e)
	_, e = conn.Exec(ctx, "SET ROLE cell_owner")
	must(e)
	_, e = conn.Exec(ctx, string(ddl))
	must(e)
	_, e = conn.Exec(ctx, "RESET ROLE")
	must(e)
	conn.Release()
	must(db.CheckBinding(ctx, service, "scheduler"))

	l, e := net.Listen("tcp", "127.0.0.1:0")
	must(e)
	addr := l.Addr().String()
	must(l.Close())
	dir := t.TempDir()
	config := filepath.Join(dir, "nats.conf")
	seed := rand.Text()
	auth := fmt.Sprintf(`accounts {
  MAIN { jetstream: enabled, users: [{user:primary,password:"%s"}] }
  OTHER { jetstream: enabled, users: [
   {user:seed,password:"%s"}
   {user:%s,password:"%s",permissions:{publish:["$JS.API.STREAM.INFO.WORK","cmd.v1.%s.echo.pure"],subscribe:["_INBOX.%s.>"]}}
  ] }
 }`, primaryPass, seed, user, brokerPass, tenant, user)
	must(os.WriteFile(config, []byte(auth), 0600))
	proc := exec.CommandContext(ctx, "nats-server", "-js", "-sd", dir, "-c", config, "-a", "127.0.0.1", "-p", strings.Split(addr, ":")[1])
	must(proc.Start())
	defer func() { _ = proc.Process.Kill(); _ = proc.Wait() }()
	brokerURL := "nats://" + addr
	var nc *nats.Conn
	for range 100 {
		nc, e = nats.Connect(brokerURL, nats.UserInfo("primary", primaryPass), nats.Timeout(time.Second))
		if e == nil {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	must(e)
	defer nc.Close()
	js, e := jetstream.New(nc)
	must(e)
	other, e := nats.Connect(brokerURL, nats.UserInfo("seed", seed))
	must(e)
	defer other.Close()
	otherJS, e := jetstream.New(other)
	must(e)

	plan, e := compiler.Child(ns, "lab.echo@1.0.0")
	must(e)
	var primary transport.Broker
	var rule store.Trigger
	pending := map[string]jetstream.Consumer{}
	for _, id := range []string{"acme", tenant} {
		p := store.Principal{Tenant: id, Namespace: ns, Actor: "kernel"}
		w := store.Principal{Tenant: id, Namespace: ns, Actor: "worker", Pool: "echo"}
		b := transport.Broker{Service: p, JS: js, DB: store.Store{Pool: pool, ID: rand.Text}, Workers: map[string]store.Principal{"echo": w}}
		if id == "acme" {
			primary = b
		} else {
			b.DB.Pool = secondary
			b.JS = otherJS
		}
		_, e = b.Setup(ctx)
		must(e)
		c, e := b.JS.Consumer(ctx, "WORK", "work-"+id+"-echo")
		must(e)
		pending[id] = c
		rel, e := b.DB.Publish(ctx, p, rand.Text(), plan.Graph(), plan.LockDigest())
		must(e)
		if id == tenant {
			rule = store.Trigger{Kind: "webhook", ID: "entry", Limit: 1, Release: rel.ID, Version: 1}
		}
		_, e = b.DB.Start(ctx, p, rand.Text(), rel.ID, rand.Text(), store.Object{"text": "sample"})
		must(e)
	}
	t.Setenv("TESSORA_SCHEDULER_TENANTS", tenant)
	t.Setenv("TESSORA_SCHEDULER_FAIR", "64,4,acme:2:48,"+tenant+":1:32")
	// A wrong secondary database credential, then a wrong broker credential,
	// must leave the primary usable. Reload the corrected credentials in place.
	var mode atomic.Int32
	profile := filepath.Join(dir, "trigger.json")
	data, e := json.Marshal([]store.Trigger{rule})
	must(e)
	must(os.WriteFile(profile, data, 0600))
	t.Setenv("TESSORA_TRIGGERS_FILE_"+tenant, profile)
	secret := rand.Text()[:16] + rand.Text()[:16]
	credential := func(key string) string {
		if key == user+".trigger-entry" {
			return secret
		}
		if key == user+".db" && mode.Load() >= 1 {
			return dbPass
		}
		if key == user+".broker" && mode.Load() >= 2 {
			return brokerPass
		}
		return "incorrect"
	}
	denied := make(chan struct{}, 2)
	acl, e := nats.Connect(brokerURL, nats.UserInfo(user, brokerPass), nats.CustomInboxPrefix("_INBOX."+user),
		nats.ErrorHandler(func(_ *nats.Conn, _ *nats.Subscription, err error) {
			if errors.Is(err, nats.ErrPermissionViolation) {
				select {
				case denied <- struct{}{}:
				default:
				}
			}
		}))
	must(e)
	defer acl.Close()
	must(acl.Publish("cmd.v1.acme.echo.pure", []byte("denied")))
	must(acl.Flush())
	select {
	case <-denied:
	case <-time.After(3 * time.Second):
		t.Fatal("cross-tenant publish did not report a permissions error")
	}
	health := new(schedulerHealth)

	run, stop := context.WithCancel(ctx)
	defer stop()
	h := schedulerHost{ingress: new(tenantIngress), postgres: endpoint.Host, database: "scheduler_cell", broker: brokerURL, credential: credential, health: health}
	must(startScheduling(run, primary, h))
	wait := func(condition func() bool) {
		t.Helper()
		for !condition() {
			select {
			case <-ctx.Done():
				t.Fatal("scheduler progress timed out")
			case <-time.After(20 * time.Millisecond):
			}
		}
	}
	wait(func() bool { return health.slots[1].failures.Load() > 0 && health.slots[0].healthy(time.Now()) })
	if health.slots[1].healthy(time.Now()) {
		t.Fatal("bad database password marked healthy")
	}
	for _, id := range []string{"acme", tenant} {
		c := pending[id]
		if id == tenant {
			mode.Store(1)
			before := health.slots[1].failures.Load()
			wait(func() bool { return health.slots[1].failures.Load() > before })
			state, e := c.Info(ctx)
			must(e)
			if state.NumPending != 0 || health.slots[1].healthy(time.Now()) {
				t.Fatal("invalid secondary credentials dispatched work")
			}
			mode.Store(2)
		}
		msg, e := c.Next(jetstream.FetchMaxWait(6 * time.Second))
		must(e)
		var f struct{ Tenant, Namespace string }
		must(json.Unmarshal(msg.Data(), &f))
		if f.Tenant != id || f.Namespace != ns {
			t.Fatal("dispatch escaped scope")
		}
		must(msg.DoubleAck(ctx))
	}
	for {
		var n int
		e = admin.QueryRow(ctx, `SELECT count(DISTINCT tenant) FROM wf.outbox WHERE ns=$1 AND published_at IS NOT NULL`, ns).Scan(&n)
		must(e)
		if n == 2 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	wait(func() bool { return health.slots[1].healthy(time.Now()) })
	// Hold the primary pack lock until the secondary has published.
	// This exercises a real blocked backend, not a fast configuration error.
	lock, e := admin.Begin(ctx)
	must(e)
	defer lock.Rollback(ctx)
	_, e = lock.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,1))", "acme/"+ns+"/pack-reader")
	must(e)
	wait(func() bool {
		var blocked bool
		must(admin.QueryRow(ctx, "SELECT EXISTS(SELECT FROM pg_stat_activity WHERE datname=current_database() AND usename='scheduler' AND wait_event='advisory')").Scan(&blocked))
		return blocked
	})
	var secondaryRelease string
	must(admin.QueryRow(ctx, "SELECT id FROM wf.releases WHERE tenant=$1 AND ns=$2", tenant, ns).Scan(&secondaryRelease))
	otherDB := store.Store{Pool: secondary, ID: rand.Text}
	otherService := store.Principal{Tenant: tenant, Namespace: ns, Actor: "kernel"}
	independent, e := otherDB.Start(ctx, otherService, rand.Text(), secondaryRelease, rand.Text(), store.Object{"text": "independent"})
	must(e)
	independentMsg, e := pending[tenant].Next(jetstream.FetchMaxWait(4 * time.Second))
	must(e)
	var observed struct {
		ExecutionID string
		Tenant      string
	}
	must(json.Unmarshal(independentMsg.Data(), &observed))
	if observed.ExecutionID != independent.ID || observed.Tenant != tenant {
		t.Fatal("not the new independent dispatch")
	}
	must(independentMsg.DoubleAck(ctx))
	routes := http.NewServeMux()
	routes.Handle("/tenants/{tenant}/", h.ingress)
	for _, tc := range []struct {
		tenant string
		want   int
	}{{"acme", 401}, {tenant, 200}} {
		p := otherService
		p.Tenant = tc.tenant
		req, err := rule.Address(p).Request(ctx, "http://local/tenants/"+tenant, trigger.Event{ID: "entry", Input: store.Object{"text": "ok"}}, []byte(secret), time.Now())
		must(err)
		w := httptest.NewRecorder()
		routes.ServeHTTP(w, req)
		if w.Code != tc.want {
			t.Fatalf("tenant trigger got %d want %d", w.Code, tc.want)
		}
	}
	triggered, e := pending[tenant].Next(jetstream.FetchMaxWait(5 * time.Second))
	must(e)
	must(json.Unmarshal(triggered.Data(), &observed))
	if observed.Tenant != tenant || observed.ExecutionID == independent.ID {
		t.Fatal("trigger isolation")
	}
	must(triggered.DoubleAck(ctx))
	wait(func() bool { return health.slots[0].failures.Load() > 0 && !health.slots[0].healthy(time.Now()) })
	must(lock.Rollback(ctx))
	wait(func() bool { return health.slots[0].healthy(time.Now()) })
	// Revoke a live binding, then prove dispatch continues for the other login.
	_, e = admin.Exec(ctx, "DELETE FROM wf_security.binding WHERE login=$1", user)
	must(e)
	wait(func() bool { return !health.slots[1].healthy(time.Now()) })
	var rel string
	must(admin.QueryRow(ctx, "SELECT id FROM wf.releases WHERE tenant='acme' AND ns=$1", ns).Scan(&rel))
	_, e = primary.DB.Start(ctx, primary.Service, rand.Text(), rel, rand.Text(), store.Object{"text": "still running"})
	must(e)
	more, e := pending["acme"].Next(jetstream.FetchMaxWait(4 * time.Second))
	must(e)
	must(more.DoubleAck(ctx))
	recorder := httptest.NewRecorder()
	health.metrics(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})).ServeHTTP(recorder, httptest.NewRequest("GET", "/metrics", nil))
	text := recorder.Body.String()
	if !strings.Contains(text, `tessora_scheduler_up{slot="0"} 1`) || !strings.Contains(text, `tessora_scheduler_up{slot="1"} 0`) || !strings.Contains(text, `tessora_scheduler_pending{slot="1"} NaN`) || strings.Contains(text, tenant) || strings.Contains(text, dbPass) {
		t.Fatal("incorrect scheduler health")
	}
	_, e = admin.Exec(ctx, "INSERT INTO wf_security.binding SELECT rolname,oid,$2,$3 FROM pg_roles WHERE rolname=$1", user, tenant, ns)
	must(e)
	wait(func() bool { return health.slots[1].healthy(time.Now()) })
	stop()
}

// Deliberately change both transaction settings and the effective role.
// A legitimate same-scope read proves the fixture is populated.
func verifyScopes(t *testing.T, admin, a, b *pgxpool.Pool, tenant, ns string) {
	t.Helper()
	ctx := t.Context()
	_, err := admin.Exec(ctx, `INSERT INTO wf.sweep_retry VALUES
 ('acme',$2,'timer','item',1,1,now()), ($1,$2,'timer','item',1,1,now()), ($1,'other','lease','item',1,1,now())`, tenant, ns)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		pool       *pgxpool.Pool
		tenant, ns string
		valid      bool
	}{
		{a, "acme", ns, true}, {b, tenant, ns, true}, {a, tenant, ns, false}, {b, "acme", ns, false}, {b, tenant, "other", false},
	} {
		err := pgx.BeginFunc(ctx, tc.pool, func(tx pgx.Tx) error {
			if _, e := tx.Exec(ctx, "SET LOCAL ROLE tessora_runtime"); e != nil {
				return e
			}
			if _, e := tx.Exec(ctx, "SELECT set_config('wf.tenant',$1,true),set_config('wf.ns',$2,true)", tc.tenant, tc.ns); e != nil {
				return e
			}
			var n int
			if e := tx.QueryRow(ctx, "SELECT count(*) FROM wf.sweep_retry").Scan(&n); e != nil {
				return e
			}
			if tc.valid {
				if n != 1 {
					t.Fatal("missing own row")
				}
				tag, e := tx.Exec(ctx, "DELETE FROM wf.sweep_retry")
				if e != nil {
					return e
				}
				if tag.RowsAffected() != 0 {
					t.Fatal("removed recent retry")
				}
				return nil
			}
			if n != 0 {
				t.Fatal("foreign rows visible")
			}
			tag, e := tx.Exec(ctx, "DELETE FROM wf.sweep_retry")
			if e != nil {
				return e
			}
			if tag.RowsAffected() != 0 {
				t.Fatal("foreign delete")
			}
			_, e = tx.Exec(ctx, "INSERT INTO wf.sweep_retry VALUES($1,$2,'timer','forbidden',1,1,now())", tc.tenant, tc.ns)
			return e
		})
		if tc.valid {
			if err != nil {
				t.Fatal(err)
			}
		} else {
			var pe *pgconn.PgError
			if !errors.As(err, &pe) || pe.Code != "42501" {
				t.Fatal("expected row policy rejection", err)
			}
		}
	}
}
func TestSchedulerStatusExpiry(t *testing.T) {
	var s laneStatus
	now := time.Now()
	if s.healthy(now) {
		t.Fatal("unprobed")
	}
	s.sample([]store.QueueStats{{Pending: 3, Oldest: 1.2}, {Pending: 4, Oldest: 2.4}})
	s.turn.Store(now.UnixNano())
	if !s.healthy(now) || s.healthy(now.Add(time.Minute)) || s.pending.Load() != 7 || s.oldestMS.Load() != 2400 {
		t.Fatal("invalid health sample")
	}
}

func TestMetricFormat(t *testing.T) {
	h := schedulerHealth{slots: make([]laneStatus, 2)}
	h.slots[0].sample([]store.QueueStats{{Pending: 3, Oldest: 1.25}})
	h.slots[0].turn.Store(time.Now().UnixNano())
	w := httptest.NewRecorder()
	h.metrics(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})).ServeHTTP(w, httptest.NewRequest("GET", "/metrics", nil))
	text := w.Body.String()
	for _, want := range []string{`pending{slot="0"} 3`, `oldest_seconds{slot="0"} 1.250`, `pending{slot="1"} NaN`, `oldest_seconds{slot="1"} NaN`} {
		if strings.Contains(text, "%!") || !strings.Contains(text, want) {
			t.Fatalf("missing %q in %s", want, text)
		}
	}
}
