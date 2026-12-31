package transport

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

// heard collects the subjects that one connection receives.
type heard struct {
	mu       sync.Mutex
	subjects map[string]bool
}

func (h *heard) all() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]string, 0, len(h.subjects))
	for s := range h.subjects {
		out = append(out, s)
	}
	return out
}

// covers says whether a stream subject with wildcards takes a subject.
func covers(pattern, subject string) bool {
	p, s := strings.Split(pattern, "."), strings.Split(subject, ".")
	for i, token := range p {
		if token == ">" {
			return len(s) > i
		}
		if i >= len(s) || token != "*" && token != s[i] {
			return false
		}
	}
	return len(p) == len(s)
}

// One site of a company with several sites, as decisions 4 and 5 of ADR 006
// describe it. The site's NATS has a JetStream of its own under its own
// domain and joins the hub as a leaf node. Tessora uses an account that
// exists only inside the site. A second account is bound to the leaf
// connection and carries what crosses between sites.
//
// The two checks of the phase 2 verification, which need configuration
// only. While the leaf connection is cut, a run inside the site starts and
// completes. And nothing that Tessora publishes in site A arrives in site B
// or at the hub, while the account of the leaf connection does cross.
func TestSiteBehindLeaf(t *testing.T) {
	if os.Getenv("TESSORA_TEST_DATABASE") == "" {
		t.Skip("requires ephemeral PostgreSQL and nats-server")
	}
	hub, leaf, a, b := freeAddress(t), freeAddress(t), freeAddress(t), freeAddress(t)
	configuredNATS(t, fmt.Sprintf(`listen: %q
server_name: hub
jetstream { store_dir: %q, domain: hub }
accounts {
  EXCHANGE { jetstream: enabled, users: [ { user: exchange, password: exchange } ] }
}
leafnodes { listen: %q }
`, hub, t.TempDir(), leaf))
	site := func(name, address string) *link {
		k := newLink(t, "nats://"+leaf)
		// The site uses no address but the configured one, so a cut stays a cut.
		configuredNATS(t, fmt.Sprintf(`listen: %q
server_name: site-%s
jetstream { store_dir: %q, domain: %s }
accounts {
  TESSORA { jetstream: enabled, users: [ { user: tessora, password: tessora } ] }
  EXCHANGE { users: [ { user: exchange, password: exchange } ] }
}
leafnodes { remotes: [ { url: %q, account: EXCHANGE, ignore_discovered_servers: true } ] }
`, address, name, t.TempDir(), name, strings.Replace(k.url(), "nats://", "nats://exchange:exchange@", 1)))
		return k
	}
	toA := site("a", a)
	site("b", b)
	connect := func(account, address string) *nats.Conn {
		var nc *nats.Conn
		var err error
		for range 100 {
			nc, err = nats.Connect("nats://"+account+":"+account+"@"+address, nats.MaxReconnects(-1), nats.ReconnectWait(100*time.Millisecond))
			if err == nil {
				break
			}
			time.Sleep(30 * time.Millisecond)
		}
		check(t, err)
		t.Cleanup(nc.Close)
		return nc
	}
	listen := func(nc *nats.Conn) *heard {
		h := &heard{subjects: map[string]bool{}}
		_, err := nc.Subscribe(">", func(m *nats.Msg) {
			h.mu.Lock()
			h.subjects[m.Subject] = true
			h.mu.Unlock()
		})
		check(t, err)
		check(t, nc.Flush())
		return h
	}
	// Everything that reaches site B in either account, and the hub.
	elsewhere := map[string]*heard{
		"Tessora's account in site B":  listen(connect("tessora", b)),
		"the exchange account, site B": listen(connect("exchange", b)),
		"the exchange account, hub":    listen(connect("exchange", hub)),
	}

	l := newRuntimeLabAt(t, "nats://tessora:tessora@"+a)
	// What Tessora publishes inside site A, read after the lab's own
	// connection so that the subscription sees all of it.
	inside := listen(connect("tessora", a))
	l.service()
	l.results()
	length, echo := l.runtime("length", "site-a-1", l.url, nil), l.runtime("echo", "site-a-2", l.url, nil)
	l.active(length, echo)
	// The binaries have no setting for a JetStream domain and need none
	// inside a site: a local connection reaches the site's own JetStream.
	info, err := l.b.JS.AccountInfo(l.ctx)
	check(t, err)
	if info.Domain != "a" {
		t.Fatal("the site's JetStream domain: ", info.Domain)
	}

	// The exchange account crosses the leaf connection: site B answers a
	// request from site A, through the hub.
	answering := connect("exchange", b)
	_, err = answering.Subscribe("exchange.probe", func(m *nats.Msg) { _ = m.Respond(nil) })
	check(t, err)
	asking := connect("exchange", a)
	reaches := func() bool {
		_, err := asking.Request("exchange.probe", nil, 300*time.Millisecond)
		return err == nil
	}
	finish := func(what string) {
		t.Helper()
		run := l.start()
		task := l.take(length)
		if delivered, err := length.Complete(l.ctx, task.ID, map[string]any{"length": 5}); err != nil || !delivered {
			t.Fatal(what, ", length: ", delivered, err)
		}
		other := l.take(echo)
		if delivered, err := echo.Complete(l.ctx, other.ID, map[string]any{"text": "hello"}); err != nil || !delivered {
			t.Fatal(what, ", echo: ", delivered, err)
		}
		l.until("the run to complete "+what, l.count("runs WHERE id=$1 AND state='COMPLETED'", run.ID))
	}
	l.until("the sites to reach each other", reaches)
	finish("while the site is attached")

	toA.cut()
	l.until("the cut between site A and the hub", func() bool { return !reaches() })
	finish("while the site is cut off")
	for _, rt := range []testRuntime{length, echo} {
		if h := rt.Health(); !h.Live || h.Broker != "connected" || !h.Registered {
			t.Fatal("a Runtime inside the site noticed the cut: ", h)
		}
	}

	toA.restore()
	l.until("the sites to reach each other again", reaches)
	finish("after the site is attached again")
	// The answer to this request crossed after anything that the runs
	// above could have sent the same way.
	if !reaches() {
		t.Fatal("the leaf connection dropped at the end")
	}

	// Tessora's work was published in site A, and the listener saw it.
	work, err := l.b.JS.Stream(l.ctx, "WORK")
	check(t, err)
	local := inside.all()
	dispatches := 0
	for _, s := range local {
		for _, pattern := range work.CachedInfo().Config.Subjects {
			if covers(pattern, s) {
				dispatches++
			}
		}
	}
	if dispatches == 0 {
		t.Fatal("no work subject was heard inside site A: ", local)
	}
	// None of it arrived anywhere else, and Tessora's account in site B
	// received nothing at all.
	for where, h := range elsewhere {
		got := map[string]bool{}
		for _, s := range h.all() {
			got[s] = true
		}
		for _, s := range local {
			if got[s] {
				t.Fatal("a subject of site A arrived in ", where, ": ", s)
			}
		}
		if where == "Tessora's account in site B" && len(got) != 0 {
			t.Fatal(where, " received: ", h.all())
		}
	}
	// The same listeners do hear what crosses: the request went by the hub
	// and reached site B's exchange account.
	for _, where := range []string{"the exchange account, site B", "the exchange account, hub"} {
		crossed := false
		for _, s := range elsewhere[where].all() {
			crossed = crossed || s == "exchange.probe"
		}
		if !crossed {
			t.Fatal(where, " did not hear the request that crosses")
		}
	}
	// The hub's JetStream is a different one.
	far, err := jetstream.NewWithDomain(connect("exchange", hub), "hub")
	check(t, err)
	if _, err = far.Stream(l.ctx, "WORK"); err == nil {
		t.Fatal("the hub has the site's work stream")
	}
}
