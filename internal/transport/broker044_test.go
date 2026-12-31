package transport

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"example.com/tessora/internal/store"
)

// server044 holds one loopback nats-server. The tenant account owns the
// streams. The outside account shares the server and nothing else.
type server044 struct {
	url, tenant                string
	scheduler, worker, outside string
}

// start044 launches a private server for this test with fresh passwords.
// The echo worker receives exactly what sdk/go/worker.go uses: its durable's
// lookup, pull and acknowledgement subjects, its own result subject and a
// private reply inbox.
func start044(t *testing.T, tenant string) server044 {
	t.Helper()
	if _, err := exec.LookPath("nats-server"); err != nil {
		t.Skip("requires nats-server")
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	check(t, err)
	addr := listener.Addr().String()
	check(t, listener.Close())
	s := server044{url: "nats://" + addr, tenant: tenant, scheduler: rand.Text(), worker: rand.Text(), outside: rand.Text()}
	dir := t.TempDir()
	durable := "work-" + tenant + "-echo"
	config := fmt.Sprintf(`listen: "%[1]s"
jetstream {store_dir: "%[2]s"}
accounts {
 "tenant-%[3]s": {jetstream: enabled, users: [
  {user: scheduler, password: "%[4]s"}
  {user: echo, password: "%[5]s", permissions: {
   publish: ["$JS.API.CONSUMER.INFO.WORK.%[6]s", "$JS.API.CONSUMER.MSG.NEXT.WORK.%[6]s", "$JS.ACK.WORK.%[6]s.>", "evt.v1.%[3]s.echo.result", "ts.v1.%[3]s.lab.runtime.echo.*.*.rpc.*"]
   subscribe: ["_INBOX.echo.>", "ts.v1.%[3]s.lab.runtime.echo.*.*.reply.*", "ts.v1.%[3]s.lab.runtime.echo.desired"]
  }}
 ]}
 outside: {jetstream: enabled, users: [{user: outsider, password: "%[7]s"}]}
}
`, addr, filepath.Join(dir, "store"), tenant, s.scheduler, s.worker, durable, s.outside)
	file := filepath.Join(dir, "nats.conf")
	check(t, os.WriteFile(file, []byte(config), 0600))
	cmd := exec.Command("nats-server", "-c", file)
	cmd.Env = []string{"HOME=" + dir}
	check(t, cmd.Start())
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	return s
}

// connect044 waits for the server to accept the first connection. Each
// user replies on its own inbox prefix, as the deployed roles do.
func (s server044) connect044(t *testing.T, user, password string, options ...nats.Option) *nats.Conn {
	t.Helper()
	options = append([]nats.Option{nats.UserInfo(user, password), nats.CustomInboxPrefix("_INBOX." + user), nats.Timeout(time.Second), nats.NoReconnect()}, options...)
	var nc *nats.Conn
	var err error
	for range 100 {
		if nc, err = nats.Connect(s.url, options...); err == nil {
			t.Cleanup(nc.Close)
			return nc
		}
		if errors.Is(err, nats.ErrAuthorization) {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatal(user, err)
	return nil
}

// restrict044 proves what the echo worker and a neighbour cannot do. It
// runs after Setup, on connections that are closed before it returns.
func (s server044) restrict044(t *testing.T, kernel jetstream.JetStream) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	violations := make(chan error, 16)
	probe := s.connect044(t, "echo", s.worker, nats.ErrorHandler(func(_ *nats.Conn, _ *nats.Subscription, err error) {
		select {
		case violations <- err:
		default:
		}
	}))
	defer probe.Close()
	refused := func(what string) {
		t.Helper()
		check(t, probe.Flush())
		select {
		case err := <-violations:
			if !strings.Contains(strings.ToLower(err.Error()), "permissions violation") {
				t.Fatalf("%s: %v", what, err)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s was allowed", what)
		}
	}
	tenant := s.tenant
	for _, subject := range []string{
		"cmd.v1." + tenant + ".echo.pure",                           // forge its own dispatch
		"cmd.v1." + tenant + ".length.pure",                         // forge a dispatch for another pool
		"evt.v1." + tenant + ".length.result",                       // answer for another pool
		"evt.v1.other.echo.result",                                  // answer for another tenant
		"agent.v1." + tenant + ".echo",                              // reach the agent stream
		"notify.v1." + tenant + ".human",                            // notify a person
		"$JS.API.INFO",                                              // account inventory
		"$JS.API.STREAM.INFO.WORK",                                  // stream inspection
		"$JS.API.STREAM.PURGE.WORK",                                 // destroy queued work
		"$JS.API.STREAM.DELETE.RESULTS",                             // destroy results
		"$JS.API.STREAM.MSG.GET.RESULTS",                            // read a stored result
		"$JS.API.CONSUMER.CREATE.WORK",                              // attach a new reader
		"$JS.API.CONSUMER.DELETE.WORK.work-" + tenant + "-echo",     // remove its own durable
		"$JS.API.CONSUMER.INFO.WORK.work-" + tenant + "-length",     // inspect another pool
		"$JS.API.CONSUMER.MSG.NEXT.WORK.work-" + tenant + "-length", // take another pool's work
		"$JS.API.CONSUMER.MSG.NEXT.RESULTS.kernel-" + tenant,        // take the kernel's results
		"$JS.ACK.RESULTS.kernel-" + tenant + ".1.1.1.1.0",           // acknowledge for the kernel
	} {
		check(t, probe.Publish(subject, []byte("{}")))
		refused("publish " + subject)
	}
	for _, subject := range []string{">", "cmd.v1.>", "evt.v1.>", "evt.v1." + tenant + ".echo.result", "_INBOX.scheduler.>", "_INBOX.>", "$JS.API.>"} {
		if _, err := probe.SubscribeSync(subject); err != nil {
			t.Fatal(subject, err)
		}
		refused("subscribe " + subject)
	}
	// Nothing the worker attempted reached a stream.
	for _, name := range []string{"WORK", "RESULTS", "AGENTS", "NOTIFICATIONS"} {
		stream, err := kernel.Stream(ctx, name)
		check(t, err)
		if n := stream.CachedInfo().State.Msgs; n != 0 {
			t.Fatalf("%s holds %d refused messages", name, n)
		}
	}
	// The grant is sufficient for the lookup the SDK worker starts with.
	allowed, err := jetstream.New(probe)
	check(t, err)
	if _, err = allowed.Consumer(ctx, "WORK", "work-"+tenant+"-echo"); err != nil {
		t.Fatal("worker cannot find its own durable: ", err)
	}
	select {
	case err = <-violations:
		t.Fatal("permitted lookup was refused: ", err)
	default:
	}

	// A wrong or cross-account password never authenticates.
	for user, password := range map[string]string{"echo": s.scheduler, "scheduler": s.worker, "outsider": s.worker, "unknown": s.worker} {
		nc, err := nats.Connect(s.url, nats.UserInfo(user, password), nats.Timeout(time.Second), nats.NoReconnect())
		if err == nil {
			nc.Close()
			t.Fatal("authenticated ", user)
		}
	}
	// Another account on the same server sees none of the tenant's streams
	// and its messages never enter them.
	neighbour := s.connect044(t, "outsider", s.outside)
	defer neighbour.Close()
	other, err := jetstream.New(neighbour)
	check(t, err)
	for _, name := range []string{"WORK", "RESULTS"} {
		if _, err = other.Stream(ctx, name); !errors.Is(err, jetstream.ErrStreamNotFound) {
			t.Fatalf("neighbour account reached %s: %v", name, err)
		}
	}
	check(t, neighbour.Publish("evt.v1."+tenant+".echo.result", []byte("{}")))
	check(t, neighbour.Publish("cmd.v1."+tenant+".echo.pure", []byte("{}")))
	check(t, neighbour.Flush())
	for _, name := range []string{"WORK", "RESULTS"} {
		stream, err := kernel.Stream(ctx, name)
		check(t, err)
		info, err := stream.Info(ctx)
		check(t, err)
		if info.State.Msgs != 0 {
			t.Fatalf("%s accepted a message from another account", name)
		}
	}
}

// broker044 gives each caller its own loopback broker. It returns the
// kernel's Broker after Setup, its results consumer, and the test server
// whose restricted echo credentials go to the worker subprocess. The
// caller owns the HTTP API, the worker, dispatch and collection. The server
// and all connections stop with the test.
func broker044(t *testing.T, l *lab) (Broker, jetstream.Consumer, server044) {
	t.Helper()
	s := start044(t, l.scope.Tenant)
	kernel, err := jetstream.New(s.connect044(t, "scheduler", s.scheduler))
	check(t, err)
	echo := store.Principal{Tenant: l.scope.Tenant, Namespace: l.scope.Namespace, Actor: "worker-echo", Pool: "echo"}
	b := Broker{JS: kernel, DB: l.db, Service: l.scope, Workers: map[string]store.Principal{"echo": echo}}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	results, err := b.Setup(ctx)
	check(t, err)
	s.restrict044(t, kernel)
	return b, results, s
}
