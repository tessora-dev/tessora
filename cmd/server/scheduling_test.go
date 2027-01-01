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

	"example.com/tessora/internal/bpm"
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

// hostCell is the disposable two-tenant fixture behind the scheduler host
// tests: the primary login for acme, a secondary login for a fresh tenant,
// and a broker with one account for each.
type hostCell struct {
	t                               *testing.T
	ctx                             context.Context
	admin, pool, secondary          *pgxpool.Pool
	primaryURL, postgres, brokerURL string
	dir, tenant, user, ns           string
	dbPass, brokerPass, primaryPass string
	primary                         transport.Broker
	rule                            store.Trigger
	pending                         map[string]jetstream.Consumer
	started                         map[string]string
}

func (c *hostCell) must(e error) {
	c.t.Helper()
	if e != nil {
		c.t.Fatal(e)
	}
}

// openHostCell creates the secondary login and binds both logins to a fresh
// namespace. A login has one binding, so each test takes over the scheduler
// login from the test before it and releases both logins when it ends.
func openHostCell(t *testing.T, limit time.Duration) *hostCell {
	t.Helper()
	c := &hostCell{t: t, pending: map[string]jetstream.Consumer{}, started: map[string]string{}}
	must := c.must
	endpoint, e := url.Parse(os.Getenv("TESSORA_TEST_DATABASE"))
	must(e)
	adminEndpoint, e := url.Parse(os.Getenv("TESSORA_TEST_ADMIN"))
	must(e)
	if endpoint.Hostname() != "127.0.0.1" || adminEndpoint.Host != endpoint.Host || adminEndpoint.Path != "/postgres" || endpoint.Path != "/postgres" {
		t.Fatal("loopback database required")
	}
	ctx, cancel := context.WithTimeout(t.Context(), limit)
	t.Cleanup(cancel)
	c.ctx = ctx
	c.tenant = "test" + strings.ToLower(rand.Text()[:10])
	c.user = "scheduler_" + c.tenant
	c.dbPass, c.brokerPass, c.primaryPass = rand.Text(), rand.Text(), rand.Text()
	adminEndpoint.Path = "/scheduler_cell"
	endpoint.Path = adminEndpoint.Path
	c.postgres, c.primaryURL = endpoint.Host, endpoint.String()
	c.admin, e = pgxpool.New(ctx, adminEndpoint.String())
	must(e)
	t.Cleanup(c.admin.Close)
	// Both values are from the test's fixed alphabet. The role belongs to
	// this ephemeral database cluster and disappears with that container.
	_, e = c.admin.Exec(ctx, "CREATE ROLE "+c.user+" LOGIN NOSUPERUSER NOBYPASSRLS IN ROLE tessora_runtime PASSWORD '"+c.dbPass+"'")
	if e != nil {
		t.Fatal("creating isolated secondary role")
	}
	c.pool, e = pgxpool.New(ctx, c.primaryURL)
	must(e)
	t.Cleanup(c.pool.Close)
	endpoint.User = url.UserPassword(c.user, c.dbPass)
	c.secondary, e = pgxpool.New(ctx, endpoint.String())
	must(e)
	t.Cleanup(c.secondary.Close)
	c.ns = strings.ToLower(rand.Text())
	_, e = c.admin.Exec(ctx, "DELETE FROM wf_security.binding WHERE login='scheduler'")
	must(e)
	// Registered after the pools, so it runs before they close. The test
	// context has ended by then.
	t.Cleanup(func() {
		end, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		if _, err := c.admin.Exec(end, "DELETE FROM wf_security.dispatch_gate WHERE ns=$1", c.ns); err != nil {
			t.Error("releasing test gate", err)
		}
		if _, err := c.admin.Exec(end, "DELETE FROM wf_security.binding WHERE login IN ('scheduler',$1)", c.user); err != nil {
			t.Error("releasing scheduler logins: ", err)
		}
	})
	_, e = c.admin.Exec(ctx, `INSERT INTO wf_security.binding SELECT rolname,oid,CASE WHEN rolname='scheduler' THEN 'acme' ELSE $2 END,$3 FROM pg_roles WHERE rolname IN ('scheduler',$1)`, c.user, c.tenant, c.ns)
	must(e)
	verifyScopes(t, c.admin, c.pool, c.secondary, c.tenant, c.ns)
	return c
}

// connect opens one more primary broker connection, as another replica would.
func (c *hostCell) connect() jetstream.JetStream {
	c.t.Helper()
	var nc *nats.Conn
	var e error
	for range 100 {
		nc, e = nats.Connect(c.brokerURL, nats.UserInfo("primary", c.primaryPass), nats.Timeout(time.Second))
		if e == nil {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	c.must(e)
	c.t.Cleanup(nc.Close)
	js, e := jetstream.New(nc)
	c.must(e)
	return js
}

// launch starts the broker, publishes one release per tenant and starts one
// run on each. Nothing is dispatched until a scheduler runs.
func (c *hostCell) launch() {
	c.t.Helper()
	t, ctx, must := c.t, c.ctx, c.must
	tenant, user, ns := c.tenant, c.user, c.ns
	l, e := net.Listen("tcp", "127.0.0.1:0")
	must(e)
	addr := l.Addr().String()
	must(l.Close())
	c.dir = t.TempDir()
	config := filepath.Join(c.dir, "nats.conf")
	seed := rand.Text()
	auth := fmt.Sprintf(`accounts {
  MAIN { jetstream: enabled, users: [{user:primary,password:"%s"}] }
  OTHER { jetstream: enabled, users: [
   {user:seed,password:"%s"}
   {user:%s,password:"%s",permissions:{publish:["$JS.API.STREAM.INFO.WORK","cmd.v1.%s.echo.pure"],subscribe:["_INBOX.%s.>"]}}
  ] }
 }`, c.primaryPass, seed, user, c.brokerPass, tenant, user)
	must(os.WriteFile(config, []byte(auth), 0600))
	proc := exec.CommandContext(ctx, "nats-server", "-js", "-sd", c.dir, "-c", config, "-a", "127.0.0.1", "-p", strings.Split(addr, ":")[1])
	must(proc.Start())
	t.Cleanup(func() { _ = proc.Process.Kill(); _ = proc.Wait() })
	c.brokerURL = "nats://" + addr
	js := c.connect()
	other, e := nats.Connect(c.brokerURL, nats.UserInfo("seed", seed))
	must(e)
	t.Cleanup(other.Close)
	otherJS, e := jetstream.New(other)
	must(e)

	plan, e := compiler.Child(ns, "lab.echo@1.0.0")
	must(e)
	for _, id := range []string{"acme", tenant} {
		p := store.Principal{Tenant: id, Namespace: ns, Actor: "kernel"}
		w := store.Principal{Tenant: id, Namespace: ns, Actor: "worker", Pool: "echo"}
		b := transport.Broker{Service: p, JS: js, DB: bpm.Install(store.Store{Pool: c.pool, ID: rand.Text}), Workers: map[string]store.Principal{"echo": w}}
		if id == "acme" {
			c.primary = b
		} else {
			b.DB.Pool = c.secondary
			b.JS = otherJS
		}
		_, e = b.Setup(ctx)
		must(e)
		consumer, e := b.JS.Consumer(ctx, "WORK", "work-"+id+"-echo")
		must(e)
		c.pending[id] = consumer
		rel, e := b.DB.Publish(ctx, p, rand.Text(), plan.Graph(), plan.LockDigest())
		must(e)
		if id == tenant {
			c.rule = store.Trigger{Kind: "webhook", ID: "entry", Limit: 1, Release: rel.ID, Version: 1}
		}
		r, e := b.DB.Start(ctx, p, rand.Text(), rel.ID, rand.Text(), store.Object{"text": "sample"})
		must(e)
		c.started[id] = r.ID
	}
}

// Exercise the server's launch path with two real principals. Only use
// disposable credentials and the private database from integration.sh.
func TestSchedulerHost(t *testing.T) {
	if os.Getenv("TESSORA_TEST_PG_CONTAINER") == "" {
		t.Skip("requires tests/integration.sh")
	}
	c := openHostCell(t, 40*time.Second)
	must, ctx, admin, pool, secondary := c.must, c.ctx, c.admin, c.pool, c.secondary
	tenant, user, ns, dbPass, brokerPass := c.tenant, c.user, c.ns, c.dbPass, c.brokerPass
	var e error
	// A same-name replacement with an unconditional guard must not pass startup.
	db := bpm.Install(store.Store{Pool: pool})
	service := store.Principal{Tenant: "acme", Namespace: ns, Actor: "scheduler"}
	must(db.CheckBinding(ctx, service, "scheduler"))
	unbound, e := pgxpool.New(ctx, os.Getenv("TESSORA_TEST_DATABASE"))
	must(e)
	if (bpm.Install(store.Store{Pool: unbound})).CheckBinding(ctx, service, "scheduler") == nil {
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

	c.launch()
	dir, brokerURL, primary, rule, pending := c.dir, c.brokerURL, c.primary, c.rule, c.pending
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
	h := schedulerHost{ingress: new(tenantIngress), postgres: c.postgres, database: "scheduler_cell", broker: brokerURL, credential: credential, health: health}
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
	otherDB := bpm.Install(store.Store{Pool: secondary, ID: rand.Text})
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

// Two replicas of the server share one cell. Each has its own pools, broker
// connections and health. Dispatch is counted at the outbox and at the WORK
// consumers, where a second replica's duplicate would appear.
func TestDistributedHost048(t *testing.T) {
	if os.Getenv("TESSORA_TEST_PG_CONTAINER") == "" {
		t.Skip("requires tests/integration.sh")
	}
	c := openHostCell(t, 90*time.Second)
	c.launch()
	must, ctx, tenant, ns := c.must, c.ctx, c.tenant, c.ns
	t.Setenv("TESSORA_SCHEDULER_TENANTS", tenant)
	t.Setenv("TESSORA_SCHEDULER_FAIR", "64,4,acme:2:48,"+tenant+":1:32")
	t.Setenv("TESSORA_SCHEDULER_DISTRIBUTED", "1")
	// 0: wrong secondary database password. 2: both secondary credentials valid.
	var mode atomic.Int32
	credential := func(key string) string {
		if mode.Load() == 2 && key == c.user+".db" {
			return c.dbPass
		}
		if mode.Load() == 2 && key == c.user+".broker" {
			return c.brokerPass
		}
		return "incorrect"
	}
	type replica struct {
		health *schedulerHealth
		stop   context.CancelFunc
	}
	var replicas [2]replica
	for i := range replicas {
		b := c.primary
		if i == 1 {
			pool, e := pgxpool.New(ctx, c.primaryURL)
			must(e)
			t.Cleanup(pool.Close)
			b.DB.Pool, b.JS = pool, c.connect()
		}
		run, stop := context.WithCancel(ctx)
		defer stop()
		replicas[i] = replica{new(schedulerHealth), stop}
		must(startScheduling(run, b, schedulerHost{ingress: new(tenantIngress), postgres: c.postgres, database: "scheduler_cell", broker: c.brokerURL, credential: credential, health: replicas[i].health}))
	}
	wait := func(what string, condition func() bool) {
		t.Helper()
		for !condition() {
			select {
			case <-ctx.Done():
				t.Fatal("timed out waiting for " + what)
			case <-time.After(20 * time.Millisecond):
			}
		}
	}
	releases := map[string]string{}
	for _, id := range []string{"acme", tenant} {
		var rel string
		must(c.admin.QueryRow(ctx, "SELECT id FROM wf.releases WHERE tenant=$1 AND ns=$2", id, ns).Scan(&rel))
		releases[id] = rel
	}
	expected := map[string]map[string]bool{"acme": {c.started["acme"]: true}, tenant: {c.started[tenant]: true}}
	received := map[string]map[string]bool{"acme": {}, tenant: {}}
	start := func(id string) {
		t.Helper()
		b := c.primary
		if id == tenant {
			b.DB.Pool = c.secondary
		}
		p := store.Principal{Tenant: id, Namespace: ns, Actor: "kernel"}
		r, e := b.DB.Start(ctx, p, rand.Text(), releases[id], rand.Text(), store.Object{"text": "sample"})
		must(e)
		expected[id][r.ID] = true
	}
	// take receives one dispatch for a tenant. A run delivered twice, a run
	// nobody started or another scope's work fails the test.
	take := func(id string, limit time.Duration) {
		t.Helper()
		msg, e := c.pending[id].Next(jetstream.FetchMaxWait(limit))
		must(e)
		var f struct{ Tenant, Namespace, ExecutionID string }
		must(json.Unmarshal(msg.Data(), &f))
		if f.Tenant != id || f.Namespace != ns {
			t.Fatal("dispatch escaped scope")
		}
		if !expected[id][f.ExecutionID] || received[id][f.ExecutionID] {
			t.Fatal("unknown or repeated dispatch for " + id)
		}
		received[id][f.ExecutionID] = true
		must(msg.DoubleAck(ctx))
	}

	// The secondary tenant cannot log in on either replica. The primary
	// tenant is served, including work admitted during the failure.
	for i := range replicas {
		h := replicas[i].health
		wait("secondary login failure", func() bool { return h.slots[1].failures.Load() > 0 && h.slots[0].healthy(time.Now()) })
		if h.slots[1].healthy(time.Now()) {
			t.Fatal("bad database password marked healthy")
		}
	}
	take("acme", 6*time.Second)
	start("acme")
	take("acme", 6*time.Second)
	state, e := c.pending[tenant].Info(ctx)
	must(e)
	if state.NumPending != 0 || state.Delivered.Consumer != 0 {
		t.Fatal("invalid secondary credentials dispatched work")
	}

	// After recovery both replicas serve both tenants.
	mode.Store(2)
	take(tenant, 20*time.Second)
	for i := range replicas {
		h := replicas[i].health
		wait("secondary recovery", func() bool { return h.slots[1].healthy(time.Now()) && h.slots[0].healthy(time.Now()) })
	}
	for _, id := range []string{"acme", tenant} {
		start(id)
		take(id, 6*time.Second)
	}

	// Stop one replica and wait until its lanes have gone quiet, so that
	// only the survivor can dispatch the work admitted next.
	replicas[0].stop()
	stopped := replicas[0].health
	wait("stopped replica to go quiet", func() bool {
		before := [2]int64{stopped.slots[0].turn.Load(), stopped.slots[1].turn.Load()}
		time.Sleep(600 * time.Millisecond)
		return before == [2]int64{stopped.slots[0].turn.Load(), stopped.slots[1].turn.Load()}
	})
	for _, id := range []string{"acme", tenant} {
		start(id)
		take(id, 6*time.Second)
	}
	survivor := replicas[1].health
	wait("survivor health", func() bool { return survivor.slots[0].healthy(time.Now()) && survivor.slots[1].healthy(time.Now()) })
	recorder := httptest.NewRecorder()
	survivor.metrics(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})).ServeHTTP(recorder, httptest.NewRequest("GET", "/metrics", nil))
	text := recorder.Body.String()
	if !strings.Contains(text, `tessora_scheduler_up{slot="0"} 1`) || !strings.Contains(text, `tessora_scheduler_up{slot="1"} 1`) || strings.Contains(text, tenant) || strings.Contains(text, c.dbPass) {
		t.Fatal("incorrect survivor health")
	}

	// Every admitted run was published once and delivered once.
	for _, id := range []string{"acme", tenant} {
		want := len(expected[id])
		if len(received[id]) != want {
			t.Fatalf("%s received %d of %d", id, len(received[id]), want)
		}
		if extra, err := c.pending[id].Next(jetstream.FetchMaxWait(500 * time.Millisecond)); err == nil {
			t.Fatal("extra dispatch for "+id+": ", string(extra.Data()))
		}
		// A lane that starts late reopens the dispatch of still-queued work
		// once. The broker drops that copy by ID, so wait for the outbox to
		// settle and then count what the consumer saw.
		var rows, published int
		wait("outbox to settle for "+id, func() bool {
			must(c.admin.QueryRow(ctx, "SELECT count(*),count(published_at) FROM wf.outbox WHERE tenant=$1 AND ns=$2 AND subject LIKE 'cmd.%'", id, ns).Scan(&rows, &published))
			return rows == published
		})
		info, e := c.pending[id].Info(ctx)
		must(e)
		if rows != want || published != want || info.Delivered.Consumer != uint64(want) || info.NumPending != 0 || info.NumAckPending != 0 {
			t.Fatalf("%s outbox %d published %d, WORK delivered %d pending %d unacknowledged %d, want %d", id, rows, published, info.Delivered.Consumer, info.NumPending, info.NumAckPending, want)
		}
	}
	replicas[1].stop()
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
