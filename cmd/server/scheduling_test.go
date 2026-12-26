package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"example.com/tessora/internal/compiler"
	"example.com/tessora/internal/store"
	"example.com/tessora/internal/transport"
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
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	tenant := "test" + strings.ToLower(rand.Text()[:10])
	user := "scheduler_" + tenant
	dbPass, brokerPass, primaryPass := rand.Text(), rand.Text(), rand.Text()
	admin, e := pgxpool.New(ctx, os.Getenv("TESSORA_TEST_ADMIN"))
	must(e)
	defer admin.Close()
	// Both values are from the test's fixed alphabet. The role belongs to
	// this ephemeral database cluster and disappears with that container.
	_, e = admin.Exec(ctx, "CREATE ROLE "+user+" LOGIN NOSUPERUSER NOBYPASSRLS IN ROLE tessora_runtime PASSWORD '"+dbPass+"'")
	if e != nil {
		t.Fatal("creating isolated secondary role")
	}
	pool, e := pgxpool.New(ctx, os.Getenv("TESSORA_TEST_DATABASE"))
	must(e)
	defer pool.Close()
	l, e := net.Listen("tcp", "127.0.0.1:0")
	must(e)
	addr := l.Addr().String()
	must(l.Close())
	dir := t.TempDir()
	config := filepath.Join(dir, "nats.conf")
	auth := fmt.Sprintf(`authorization { users: [
 {user:primary,password:"%s"}
 {user:%s,password:"%s",permissions:{publish:["$JS.API.STREAM.INFO.WORK","cmd.v1.%s.echo.pure"],subscribe:["_INBOX.>"]}}
 ] }`, primaryPass, user, brokerPass, tenant)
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
	ns := strings.ToLower(rand.Text())
	plan, e := compiler.Child(ns, "lab.echo@1.0.0")
	must(e)
	var primary transport.Broker
	pending := map[string]jetstream.Consumer{}
	for _, id := range []string{"acme", tenant} {
		p := store.Principal{Tenant: id, Namespace: ns, Actor: "kernel"}
		w := store.Principal{Tenant: id, Namespace: ns, Actor: "worker", Pool: "echo"}
		b := transport.Broker{Service: p, JS: js, DB: store.Store{Pool: pool, ID: rand.Text}, Workers: map[string]store.Principal{"echo": w}}
		if id == "acme" {
			primary = b
		}
		_, e = b.Setup(ctx)
		must(e)
		c, e := js.Consumer(ctx, "WORK", "work-"+id+"-echo")
		must(e)
		pending[id] = c
		rel, e := b.DB.Publish(ctx, p, rand.Text(), plan.Graph(), plan.LockDigest())
		must(e)
		_, e = b.DB.Start(ctx, p, rand.Text(), rel.ID, rand.Text(), store.Object{"text": "sample"})
		must(e)
	}
	t.Setenv("TESSORA_SCHEDULER_TENANTS", tenant)
	credentials := map[string]string{user + ".db": dbPass, user + ".broker": brokerPass}
	run, stop := context.WithCancel(ctx)
	defer stop()
	must(startScheduling(run, primary, schedulerHost{postgres: endpoint.Host, broker: brokerURL, credential: func(key string) string { return credentials[key] }}))
	for id, c := range pending {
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
	stop()
}
