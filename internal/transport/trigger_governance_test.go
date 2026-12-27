package transport

import (
	"bytes"
	"context"
	"errors"
	"github.com/jackc/pgx/v5/pgxpool"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"testing"
	"time"

	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/store"
	"example.com/tessora/sdk/go/trigger"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

func TestTriggerQuotaCAS(t *testing.T) {
	b, slow, _ := triggerLab(t)
	h, op := governedHost(t, b, slow)
	key, _ := eventKey("")
	a := h.submit(t, "a", key, 200)
	h.submit(t, "b", key, 200)
	gen := int64(0)
	cmd := store.TriggerCommand{Action: "quota", Version: 1, Reference: "OPS-22", Expected: &gen, Capacity: 1}
	results := make(chan error, 2)
	for range 2 {
		go func() {
			_, err := h.db.TriggerControl(t.Context(), h.scope, store.Credentials{Token: op.Token}, h.def, cmd)
			results <- err
		}()
	}
	x, y := <-results, <-results
	if x != nil {
		x, y = y, x
	}
	if x != nil || !errors.Is(y, kernel.ErrConflict) {
		t.Fatalf("CAS %v %v", x, y)
	}
	if h.submit(t, "a", key, 200) != a {
		t.Fatal("lost in flight")
	}
	h.submit(t, "c", key, 429)
	archive := store.TriggerCommand{Action: "archive", Reference: "OPS-22", Before: time.Now().Add(time.Minute), Batch: 2}
	if h.command(t, op, archive, 200)["archived"] != float64(0) {
		t.Fatal("archived active run")
	}
	gen = 1
	cmd.Capacity = 2
	h.command(t, op, cmd, 200)
	gen = 0
	h.command(t, op, cmd, 409)
	cmd.Expected = nil
	h.command(t, op, cmd, 422)
	gen = 2
	cmd.Expected = &gen
	cmd.Capacity = 3
	h.command(t, op, cmd, 200)
	restarted, err := b.prepareTrigger(t.Context(), h.def, rotationFixture)
	check(t, err)
	restarted.submit(t, "c", key, 200)
	s := restarted.command(t, op, store.TriggerCommand{Action: "status"}, 200)
	if s["quotaGeneration"] != float64(3) || s["scopeActive"] != float64(3) || testSQL(t, b, "SELECT count(*) FROM wf.trigger_capacity WHERE actor='ops' AND reference='OPS-22'") != 3 {
		t.Fatal(s)
	}
}

func TestTriggerKeyDrain(t *testing.T) {
	b, _, fast := triggerLab(t)
	_, op := governedHost(t, b, fast)
	ctx := t.Context()
	d := store.Trigger{Kind: "jetstream", ID: "queue", Version: 1, Release: fast, Quota: 2, Limit: 2}
	old, _ := eventKey("")
	next := bytes.Repeat([]byte{8}, 32)
	read := func(name string) ([]byte, error) {
		if name == "trigger-queue."+keyFingerprint(next) {
			return next, nil
		}
		return old, nil
	}
	h, err := b.prepareTrigger(ctx, d, read)
	check(t, err)
	addr := d.Address(b.Service)
	publish := func(id string, key []byte) {
		raw, hdr, err := addr.Encode(trigger.Event{ID: id, Input: obj{"text": "hello"}}, key, time.Now())
		check(t, err)
		_, err = b.JS.PublishMsg(ctx, &nats.Msg{Subject: addr.Subject(), Data: raw, Header: nats.Header(hdr)})
		check(t, err)
	}
	pull := func() jetstream.Msg {
		m, err := h.consumer.Next(jetstream.FetchMaxWait(3 * time.Second))
		check(t, err)
		return m
	}
	rotate := func(action string, gen int64, code int) obj {
		return h.command(t, op, store.TriggerCommand{Action: action, Expected: &gen, Fingerprint: keyFingerprint(next), Reference: "OPS-21"}, code)
	}
	publish("first", old)
	one := pull()
	rotate("stageKey", 0, 200)
	if err := h.db.QuarantineTrigger(ctx, h.scope, h.def, 0, "1", "bad"); !errors.Is(err, kernel.ErrConflict) {
		t.Fatal(err)
	}
	publish("second", old)
	if rotate("cutoverKey", 1, 200)["barrier"] != float64(2) {
		t.Fatal("prefix")
	}
	publish("third", next)
	check(t, h.receive(ctx, pull()))
	rotate("retireKey", 2, 409)
	check(t, h.receive(ctx, one))
	rotate("retireKey", 2, 200)
	if _, err := h.deliver(t, trigger.Event{ID: "stale", Input: obj{"text": "old"}}); !errors.Is(err, store.ErrDenied) {
		t.Fatal(err)
	}
	h, err = b.prepareTrigger(ctx, d, func(name string) ([]byte, error) {
		if name == "trigger-queue."+keyFingerprint(next) {
			return next, nil
		}
		return nil, store.ErrDenied
	})
	check(t, err)
	check(t, h.receive(ctx, pull()))
	publish("first", next)
	check(t, h.receive(ctx, pull()))
	publish("stale", old)
	check(t, h.receive(ctx, pull()))
	gen := int64(3)
	h.command(t, op, store.TriggerCommand{Action: "stageKey", Expected: &gen, Fingerprint: keyFingerprint(old), Reference: "OPS-21"}, 403)
	if testSQL(t, b, "SELECT count(*) FROM wf.trigger_firing") != 3 || testSQL(t, b, "SELECT count(*) FROM wf.quarantine WHERE source='trigger-wire/queue'") != 1 {
		t.Fatal("missing delivery or wrong quarantine")
	}
}

type heldBody struct {
	started chan struct{}
	release chan struct{}
	*bytes.Reader
}

func (r *heldBody) Read(buf []byte) (int, error) {
	if r.started != nil {
		r.started <- struct{}{}
		r.started = nil
		<-r.release
	}
	return r.Reader.Read(buf)
}
func TestTriggerFlood(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	key, _ := eventKey("")
	mount := func(b Broker, rel string) (*http.ServeMux, func(string) *http.Request) {
		mux := http.NewServeMux()
		defs := []store.Trigger{{Kind: "webhook", ID: "alpha", Release: rel, Limit: 4}, {Kind: "webhook", ID: "beta", Release: rel, Limit: 4}}
		check(t, b.MountTriggers(ctx, mux, defs, eventKey))
		return mux, func(id string) *http.Request {
			addr := defs[0].Address(b.Service)
			addr.ID = id
			r, err := addr.Request(ctx, "http://local", trigger.Event{ID: "evt", Input: obj{"text": "data"}}, key, time.Now())
			check(t, err)
			return r
		}
	}
	a, _, fast := triggerLab(t)
	b, _, other := triggerLab(t)
	busy, req := mount(a, fast)
	free, req2 := mount(b, other)
	started, release := make(chan struct{}, maxTriggerRequests), make(chan struct{})
	defer func() {
		if release != nil {
			close(release)
		}
	}()
	done := make(chan int, maxTriggerRequests)
	for range maxTriggerRequests {
		r := req("alpha")
		_ = r.Body.Close()
		r.Body = io.NopCloser(&heldBody{started, release, bytes.NewReader(nil)})
		go func() { w := httptest.NewRecorder(); busy.ServeHTTP(w, r); done <- w.Code }()
	}
	for range maxTriggerRequests {
		select {
		case <-started:
		case <-ctx.Done():
			t.Fatal("unfilled lane")
		}
	}
	w := httptest.NewRecorder()
	busy.ServeHTTP(w, req("beta"))
	if w.Code != 429 || w.Header().Get("Retry-After") == "" {
		t.Fatal("unbounded lane", w.Code)
	}
	w = httptest.NewRecorder()
	free.ServeHTTP(w, req2("beta"))
	if w.Code != 200 {
		t.Fatal("blocked other tenant", w.Code)
	}
	close(release)
	release = nil
	for range maxTriggerRequests {
		if code := <-done; code != 401 {
			t.Fatal(code)
		}
	}
	w = httptest.NewRecorder()
	busy.ServeHTTP(w, req("beta"))
	if w.Code != 200 {
		t.Fatal("lane leaked", w.Code)
	}
}

// Order both contenders behind the same scope lock. This distinguishes
// "accepted before the drop" from using a stale snapshot after the drop.
func TestTriggerGovernanceOrder(t *testing.T) {
	for _, first := range []bool{true, false} {
		b, slow, _ := triggerLab(t)
		h, op := governedHost(t, b, slow)
		key, _ := eventKey("")
		h.submit(t, "one", key, 200)
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		tx, err := b.DB.Pool.Begin(ctx)
		check(t, err)
		defer tx.Rollback(context.Background())
		_, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,1))", b.Service.Tenant+"/lab/trigger-budget")
		check(t, err)
		adm, err := pgxpool.New(ctx, os.Getenv("TESSORA_TEST_ADMIN"))
		check(t, err)
		defer adm.Close()
		capacity, delivery := make(chan error, 1), make(chan error, 1)
		for i := 1; i <= 2; i++ {
			if (i == 1) == first {
				go func() {
					gen := int64(0)
					_, e := h.db.TriggerControl(ctx, h.scope, store.Credentials{Token: op.Token}, h.def, store.TriggerCommand{Action: "quota", Capacity: 1, Version: 1, Expected: &gen, Reference: "OPS-25"})
					capacity <- e
				}()
			} else {
				go func() {
					_, e := h.db.FireTrigger(ctx, h.scope, h.def, &trigger.Event{ID: "two", Input: obj{"text": "hello"}})
					delivery <- e
				}()
			}
			for {
				var n int
				check(t, adm.QueryRow(ctx, `WITH RECURSIVE waiters(pid) AS (
 SELECT $1::int UNION SELECT a.pid FROM pg_stat_activity a JOIN waiters w ON w.pid=ANY(pg_blocking_pids(a.pid)))
 SELECT count(*)-1 FROM waiters`, int(tx.Conn().PgConn().PID())).Scan(&n))
				if n == i {
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
		}
		check(t, tx.Commit(ctx))
		check(t, <-capacity)
		e := <-delivery
		want := 2
		if first {
			want = 1
			if !errors.Is(e, store.ErrLimit) {
				t.Fatal("admission after quota cut", e)
			}
		} else {
			check(t, e)
		}
		if testSQL(t, b, "SELECT count(*) FROM wf.trigger_firing") != want {
			t.Fatal("unexpected admission count")
		}
		h.submit(t, "three", key, 429)
	}
}

func TestTriggerGovernanceIsolation(t *testing.T) {
	b, _, fast := triggerLab(t)
	h, op := governedHost(t, b, fast)
	key, _ := eventKey("")
	ctx := t.Context()
	cfg := b.DB.Pool.Config()
	cfg.ConnConfig.RuntimeParams["default_transaction_isolation"] = "repeatable read"
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	check(t, err)
	defer pool.Close()
	stale := h.db
	stale.Pool = pool
	if _, e := stale.FireTrigger(ctx, h.scope, h.def, &trigger.Event{ID: "one", Input: obj{"text": "a"}}); !errors.Is(e, store.ErrDenied) {
		t.Fatal(e)
	}
	replica, err := b.prepareTrigger(ctx, h.def, eventKey)
	check(t, err)
	next := bytes.Repeat([]byte{8}, 32)
	for n, action := range []string{"stageKey", "cutoverKey", "retireKey"} {
		gen := int64(n)
		h.command(t, op, store.TriggerCommand{Action: action, Expected: &gen, Reference: "OPS-21", Fingerprint: keyFingerprint(next)}, 200)
		if n == 0 {
			replica.submit(t, "one", key, 200)
			replica.submit(t, "two", next, 503)
		}
	}
	replica.submit(t, "one", key, 503)
	h.submit(t, "two", next, 200)
	newer := h.def
	newer.Version++
	newer.Previous = pinForTest(t, h)
	fresh, err := b.prepareTrigger(ctx, newer, func(string) ([]byte, error) { return next, nil })
	check(t, err)
	newer.Version++
	newer.Previous = pinForTest(t, fresh)
	if _, e := b.prepareTrigger(ctx, newer, eventKey); !errors.Is(e, store.ErrDenied) {
		t.Fatal("retired key accepted through later profile", e)
	}
	if testSQL(t, b, "SELECT count(*) FROM wf.runs") != 2 {
		t.Fatal("duplicate after provisioning")
	}
}

func TestTriggerGovernanceCrash(t *testing.T) {
	if os.Getenv("TESSORA_TEST_DATABASE") == "" {
		t.Skip("requires PostgreSQL and JetStream")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 55*time.Second)
	defer cancel()
	def := func(rel string) store.Trigger {
		return store.Trigger{Kind: "jetstream", ID: "queue", Version: 1, Release: rel, Limit: 1}
	}
	if os.Getenv("TESSORA_KILL_TRIGGER") == "isolated" {
		b := testBroker(t, os.Getenv("TEST_TENANT"), os.Getenv("TEST_BROKER"))
		h, err := b.prepareTrigger(ctx, def(os.Getenv("TEST_RELEASE")), eventKey)
		check(t, err)
		m, err := h.consumer.Next(jetstream.FetchMaxWait(5 * time.Second))
		check(t, err)
		check(t, h.receive(ctx, killBeforeAck{m}))
		t.Fatal("receiver survived")
	}
	a, _, fast := triggerLab(t)
	url := localNATS(t)
	b := testBroker(t, a.Service.Tenant, url)
	h, err := b.prepareTrigger(ctx, def(fast), eventKey)
	check(t, err)
	addr := h.def.Address(h.scope)
	raw, hdr, err := addr.Encode(trigger.Event{ID: "one", Input: obj{"text": "hello"}}, h.key, time.Now())
	check(t, err)
	ack, err := b.JS.PublishMsg(ctx, &nats.Msg{Subject: addr.Subject(), Data: raw, Header: nats.Header(hdr)})
	check(t, err)
	proc := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestTriggerGovernanceCrash$")
	proc.Env = []string{"TESSORA_KILL_TRIGGER=isolated", "TEST_TENANT=" + b.Service.Tenant, "TEST_BROKER=" + url, "TEST_RELEASE=" + fast, "TESSORA_TEST_DATABASE=" + os.Getenv("TESSORA_TEST_DATABASE")}
	err = proc.Run()
	var exit *exec.ExitError
	if ctx.Err() != nil || !errors.As(err, &exit) || exit.ExitCode() != -1 {
		t.Fatal("expected hard stop", err)
	}
	info, err := h.consumer.Info(ctx)
	check(t, err)
	if info.NumAckPending != 1 || info.AckFloor.Stream >= ack.Sequence || testSQL(t, b, "SELECT count(*) FROM wf.trigger_firing") != 1 {
		t.Fatal("missed trigger commit/ACK boundary")
	}
	before := testSQL(t, b, "SELECT count(*) FROM wf.history")
	m, err := h.consumer.Next(jetstream.FetchMaxWait(40 * time.Second))
	check(t, err)
	meta, err := m.Metadata()
	check(t, err)
	if meta.Sequence.Stream != ack.Sequence || meta.NumDelivered != 2 {
		t.Fatal("wrong redelivery")
	}
	check(t, h.receive(ctx, m))
	info, err = h.consumer.Info(ctx)
	check(t, err)
	if before == 0 || testSQL(t, b, "SELECT count(*) FROM wf.history") != before || testSQL(t, b, "SELECT count(*) FROM wf.runs") != 1 || info.AckFloor.Stream != ack.Sequence || info.NumPending+uint64(info.NumAckPending) != 0 {
		t.Fatal("duplicate start or missing ACK")
	}
	t.Logf("trigger commit survived hard stop, sequence=%d deliveries=%d runs=1 unchanged history", ack.Sequence, meta.NumDelivered)
}

// On an ephemeral database only, hold the last INSERT until the test
// session is terminated. Query the blocker graph before injecting failure.
func TestTriggerGovernanceRollback(t *testing.T) {
	b, _, fast := triggerLab(t)
	h, op := governedHost(t, b, fast)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	admin, err := pgxpool.New(ctx, os.Getenv("TESSORA_TEST_ADMIN"))
	check(t, err)
	defer admin.Close()
	cfg := h.db.Pool.Config()
	cfg.MaxConns = 1
	single, err := pgxpool.NewWithConfig(ctx, cfg)
	check(t, err)
	defer single.Close()
	isolated := h.db
	isolated.Pool = single
	interrupt := func(lock, insert string, run func() error) {
		t.Helper()
		var pid int
		check(t, single.QueryRow(ctx, "SELECT pg_backend_pid()").Scan(&pid))
		tx, err := admin.Begin(ctx)
		check(t, err)
		defer tx.Rollback(context.Background())
		_, err = tx.Exec(ctx, lock)
		check(t, err)
		done := make(chan error, 1)
		go func() { done <- run() }()
		for {
			var waiting bool
			check(t, tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM pg_locks WHERE pid=$1 AND NOT granted
 AND relation=$2::regclass AND pg_backend_pid()=ANY(pg_blocking_pids(pid)))`, pid, insert).Scan(&waiting))
			if waiting {
				break
			}
			select {
			case e := <-done:
				t.Fatal("failed to reach commit barrier", e)
			case <-time.After(10 * time.Millisecond):
			}
		}
		var killed bool
		check(t, tx.QueryRow(ctx, "SELECT pg_terminate_backend($1,3000)", pid).Scan(&killed))
		check(t, tx.Rollback(ctx))
		if !killed || <-done == nil {
			t.Fatal("interrupted transaction reported success")
		}
	}
	interrupt("LOCK TABLE wf.trigger_firing IN SHARE MODE", "wf.trigger_firing", func() error {
		_, err := isolated.FireTrigger(ctx, h.scope, h.def, &trigger.Event{ID: "one", Input: obj{"text": b.Service.Tenant}})
		return err
	})
	if testSQL(t, b, "SELECT count(*) FROM wf.runs") != 0 || testSQL(t, b, "SELECT count(*) FROM wf.history") != 0 {
		t.Fatal("unreceipted root escaped rollback")
	}
	old, _ := eventKey("")
	r := h.submit(t, "one", old, 200)
	gen := int64(0)
	next := bytes.Repeat([]byte{8}, 32)
	cmds := []store.TriggerCommand{
		{Action: "archive", Version: 1, Reference: "OPS-27", Before: time.Now().Add(time.Minute), Batch: 1},
		{Action: "quota", Version: 1, Reference: "OPS-27", Expected: &gen, Capacity: 1},
		{Action: "stageKey", Version: 1, Reference: "OPS-27", Expected: &gen, Fingerprint: keyFingerprint(next), Probe: h.probe("stageKey")},
	}
	for _, c := range cmds {
		interrupt("LOCK TABLE wf.audit IN SHARE MODE", "wf.audit", func() error {
			_, err := isolated.TriggerControl(ctx, h.scope, store.Credentials{Token: op.Token}, h.def, c)
			return err
		})
		if testSQL(t, b, "SELECT (SELECT count(*) FROM wf.trigger_archive)+(SELECT count(*) FROM wf.trigger_capacity)+(SELECT count(*) FROM wf.trigger_keys WHERE generation>0)") != 0 || testSQL(t, b, "SELECT count(*) FROM wf.trigger_firing WHERE receipt IS NOT NULL") != 1 {
			t.Fatal("partial mutation", c.Action)
		}
	}
	h.submit(t, "one", next, 401)
	for _, c := range cmds {
		h.command(t, op, c, 200)
	}
	if h.submit(t, "one", next, 200) != r || testSQL(t, b, "SELECT count(*) FROM wf.runs") != 1 || testSQL(t, b, "SELECT count(*) FROM wf.trigger_firing WHERE receipt IS NULL") != 1 {
		t.Fatal("receipt was lost")
	}
}

func TestTriggerGovernanceKeyHistory(t *testing.T) {
	b, _, fast := triggerLab(t)
	h, op := governedHost(t, b, fast)
	old, _ := eventKey("")
	fresh := bytes.Repeat([]byte{8}, 32)
	d := h.def
	d.Version++
	d.Previous = pinForTest(t, h)
	h, err := b.prepareTrigger(t.Context(), d, func(string) ([]byte, error) { return fresh, nil })
	check(t, err)
	gen := int64(0)
	h.command(t, op, store.TriggerCommand{Action: "stageKey", Expected: &gen, Reference: "OPS-26", Fingerprint: keyFingerprint(old)}, 403)
	d.Version++
	d.Previous = pinForTest(t, h)
	if _, e := b.prepareTrigger(t.Context(), d, eventKey); !errors.Is(e, store.ErrDenied) {
		t.Fatal("profile reused first key", e)
	}
	q := store.Trigger{ID: "inbox", Kind: "jetstream", Version: 1, Release: fast, Limit: 1, Quota: 2}
	queue, err := b.prepareTrigger(t.Context(), q, eventKey)
	check(t, err)
	q.Version++
	q.Previous = pinForTest(t, queue)
	if _, e := b.prepareTrigger(t.Context(), q, func(string) ([]byte, error) { return fresh, nil }); !errors.Is(e, kernel.ErrConflict) {
		t.Fatal("broker key changed without rotation", e)
	}
}
