package transport

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"example.com/tessora/internal/compiler"
	"example.com/tessora/internal/store"
	"example.com/tessora/sdk/go/trigger"
	"github.com/jackc/pgx/v5"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

func triggerLab(t *testing.T) (Broker, string, string) {
	if os.Getenv("TESSORA_TEST_DATABASE") == "" {
		t.Skip("requires PostgreSQL and JetStream")
	}
	b := testBroker(t, strings.ToLower(rand.Text()), localNATS(t))
	src, err := os.ReadFile("../../examples/fork.yaml")
	check(t, err)
	publish := func(src []byte) string {
		plan, e := compiler.Compile(src)
		check(t, e)
		rel, e := b.DB.Publish(t.Context(), b.Service, rand.Text(), src, plan.LockDigest())
		check(t, e)
		return rel.ID
	}
	end := []byte("apiVersion: wf/v1\nkind: Workflow\nname: instant\nversion: 1.0.0\nnamespace: lab\nstart: first\nnodes:\n" + immediateChild)
	return b, publish(src), publish(end)
}

func TestTriggerSchedules(t *testing.T) {
	b, slow, fast := triggerLab(t)
	ctx := t.Context()
	now := time.Date(2026, 1, 1, 0, 4, 0, 0, time.UTC)
	b.DB.Now = func() time.Time { return now }
	d := store.Trigger{Kind: "interval", ID: "periodic", Batch: 2, Release: fast, Limit: 1, Seconds: 60, From: now.Add(-4 * time.Minute), Input: store.Object{"text": "tick"}}
	bad := d
	bad.Input = store.Object{"caseId": "forbidden"}
	if _, err := b.prepareTrigger(ctx, bad, nil); err == nil {
		t.Fatal("scheduled case binding")
	}
	first, err := b.prepareTrigger(ctx, d, nil)
	check(t, err)
	check(t, triggerSweep(ctx, first))
	count := func(want int) {
		t.Helper()
		if got := testSQL(t, b, "SELECT count(*) FROM wf.trigger_firing WHERE trigger_id=$1", d.ID); got != want {
			t.Fatal(got, want)
		}
	}
	count(2)
	other, err := b.prepareTrigger(ctx, d, nil)
	check(t, err)
	done := make(chan error, 2)
	for _, h := range []*triggerHost{first, other} {
		go func() { done <- triggerSweep(ctx, h) }()
	}
	check(t, <-done)
	check(t, <-done)
	count(5)
	check(t, triggerSweep(ctx, other))
	count(5)
	d.Seconds++
	if _, err = b.prepareTrigger(ctx, d, nil); err == nil {
		t.Fatal("rewound immutable schedule")
	}
	d.ID, d.Kind, d.Cron, d.Seconds, d.Release = "bycron", "cron", "*/2 * * * *", 0, slow
	cr, err := b.prepareTrigger(ctx, d, nil)
	check(t, err)
	if !errors.Is(triggerSweep(ctx, cr), store.ErrLimit) {
		t.Fatal("missing backpressure")
	}
	count(1)
	if testSQL(t, b, "SELECT count(*) FROM wf.trigger_cursor WHERE id='bycron' AND next_at=$1", now.Add(-2*time.Minute)) != 1 {
		t.Fatal("lost slot")
	}
	p := b.Service
	p.Role = "recovery"
	check(t, b.DB.Fence(ctx, p, rand.Text()))
	now = now.Add(time.Hour)
	if err = triggerSweep(ctx, first); err == nil {
		t.Fatal("ignored restore fence")
	}
}

func TestTriggerCompletion(t *testing.T) {
	b, slow, fast := triggerLab(t)
	ctx := t.Context()
	d := store.Trigger{Kind: "completion", ID: "next", Source: fast, Release: slow, Limit: 2, Batch: 8, From: time.Unix(1, 0).UTC(), Input: store.Object{"text": "ok"}}
	h, err := b.prepareTrigger(ctx, d, nil)
	check(t, err)
	check(t, triggerSweep(ctx, h))
	input := store.Object{"text": "start"}
	_, err = b.DB.Start(ctx, b.Service, rand.Text(), fast, "manual", input)
	check(t, err)
	x, err := b.prepareTrigger(ctx, store.Trigger{Kind: "interval", ID: "timed", Seconds: 3600, Batch: 1, From: time.Now().UTC().Truncate(time.Second), Input: input, Limit: 1, Release: fast}, nil)
	check(t, err)
	check(t, triggerSweep(ctx, x))
	check(t, triggerSweep(ctx, h))
	check(t, triggerSweep(ctx, h))
	if testSQL(t, b, "SELECT count(*) FROM wf.trigger_firing WHERE trigger_id='next'") != 1 || testSQL(t, b, "SELECT count(*) FROM wf.runs WHERE release_id=$1", fast) != 2 {
		t.Fatal("chained, missing or duplicate completion")
	}
}

func TestTriggerWebhook(t *testing.T) {
	b, slow, _ := triggerLab(t)
	ctx := t.Context()
	key := make([]byte, 32)
	_, err := rand.Read(key)
	check(t, err)
	keys := func(string) ([]byte, error) { return key, nil }
	d := store.Trigger{Kind: "webhook", ID: "hook", Limit: 1, Release: slow}
	if d.Address(b.Service).Path() != "/triggers/v1/hook" {
		t.Fatal("unexpected ingress path")
	}
	custom := d
	custom.ID = "custom"
	custom.Kind = "custom"
	mux := http.NewServeMux()
	check(t, b.MountTriggers(ctx, mux, []store.Trigger{d, custom}, keys))
	send := func(d store.Trigger, id, text string) *httptest.ResponseRecorder {
		r, e := d.Address(b.Service).Request(ctx, "http://localhost", trigger.Event{ID: id, Input: store.Object{"text": text}}, key, time.Now())
		if e != nil {
			panic(e)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	for _, age := range []time.Duration{0, -6 * time.Minute} {
		req, err := d.Address(b.Service).Request(ctx, "http://localhost", trigger.Event{ID: rand.Text(), Input: store.Object{"text": "denied"}}, key, time.Now().Add(age))
		check(t, err)
		if age == 0 {
			req.Header.Del(trigger.Signature)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != 401 {
			t.Fatal("unauthorized", w.Code)
		}
	}
	ch := make(chan *httptest.ResponseRecorder, 8)
	for range 8 {
		go func() { ch <- send(d, "one", "hi") }()
	}
	var first store.Run
	for range 8 {
		w := <-ch
		var run store.Run
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &run) != nil || run.ID == "" || first.ID != "" && run != first {
			t.Fatal(w.Code, w.Body.String())
		}
		first = run
	}
	if send(d, "one", "bad").Code != 409 || testSQL(t, b, "SELECT count(*) FROM wf.quarantine WHERE id='one'") != 1 {
		t.Fatal("mismatch")
	}
	if send(d, "two", "next").Code != 429 || send(custom, "one", "hi").Code != 200 {
		t.Fatal("limit or custom")
	}
	_, err = b.DB.Action(ctx, b.Service, rand.Text(), first.ID, "cancel", "test", 1)
	check(t, err)
	if send(d, "two", "next").Code != 200 {
		t.Fatal("retry lost")
	}
	p := b.Service
	p.Role = "release-admin"
	check(t, b.DB.Retire(ctx, p, slow, rand.Text()))
	mux = http.NewServeMux()
	check(t, b.MountTriggers(ctx, mux, []store.Trigger{d}, keys))
	if send(d, "one", "hi").Code != 200 || send(d, "three", "no").Code == 200 {
		t.Fatal("retired target replay")
	}
	if testSQL(t, b, "SELECT count(*) FROM wf.runs") != 3 {
		t.Fatal("orphan")
	}
}

func TestTriggerJetStream(t *testing.T) {
	b, slow, _ := triggerLab(t)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	d := store.Trigger{Kind: "jetstream", ID: "queue", Limit: 1, Release: slow}
	key := make([]byte, 32)
	_, err := rand.Read(key)
	check(t, err)
	keys := func(string) ([]byte, error) { return key, nil }
	h, err := b.prepareTrigger(ctx, d, keys)
	check(t, err)
	addr := d.Address(b.Service)
	e := trigger.Event{ID: "one", Input: store.Object{"text": "broker"}}
	publish := func() {
		raw, hdr, er := addr.Encode(e, key, time.Now())
		check(t, er)
		_, er = b.JS.PublishMsg(ctx, &nats.Msg{Subject: addr.Subject(), Data: raw, Header: nats.Header(hdr)})
		check(t, er)
	}
	next := func() jetstream.Msg {
		m, er := h.consumer.Next(jetstream.FetchMaxWait(4 * time.Second))
		check(t, er)
		return m
	}
	publish()
	m := next()
	// Commit with no ACK. Return the same stream sequence to a new host.
	run, err := b.DB.FireTrigger(ctx, h.scope, h.def, &e)
	check(t, err)
	check(t, m.Nak())
	h, err = b.prepareTrigger(ctx, d, keys)
	check(t, err)
	m = next()
	info, err := m.Metadata()
	check(t, err)
	if info.NumDelivered != 2 || info.Sequence.Stream != 1 {
		t.Fatal(info)
	}
	check(t, h.receive(ctx, m))
	for range 32 {
		e = trigger.Event{ID: rand.Text(), Input: store.Object{"caseId": "forbidden"}}
		publish()
	}
	e = trigger.Event{ID: "two", Input: store.Object{"text": "valid"}}
	publish()
	for range 32 {
		check(t, h.receive(ctx, next()))
	}
	if !errors.Is(h.receive(ctx, next()), store.ErrLimit) {
		t.Fatal("expected NAK")
	}
	_, err = b.DB.Action(ctx, b.Service, rand.Text(), run.ID, "cancel", "test", 1)
	check(t, err)
	check(t, h.receive(ctx, next()))
	_, err = b.JS.Publish(ctx, addr.Subject(), []byte("unsigned"))
	check(t, err)
	check(t, h.receive(ctx, next()))
	if testSQL(t, b, "SELECT count(*) FROM wf.runs") != 2 {
		t.Fatal("duplicate or unauthorized start")
	}
}

func triggerSweep(ctx context.Context, h *triggerHost) error {
	_, err := h.sweep(ctx)
	return err
}
func TestTriggerCatchUpLoop(t *testing.T) {
	b, _, fast := triggerLab(t)
	now := time.Now().UTC().Truncate(time.Second)
	d := store.Trigger{ID: "second", Kind: "interval", Seconds: 1, Batch: 1, From: now.Add(-10 * time.Second), Limit: 1, Input: store.Object{"text": "ok"}, Release: fast}
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	h, err := b.prepareTrigger(ctx, d, nil)
	check(t, err)
	done := make(chan struct{})
	go func() { defer close(done); h.loop(ctx) }()
	for ctx.Err() == nil {
		if testSQL(t, b, "SELECT count(*) FROM wf.trigger_cursor WHERE id='second' AND next_at>clock_timestamp()") != 0 {
			cancel()
			<-done
			if testSQL(t, b, "SELECT count(*) FROM wf.trigger_firing WHERE trigger_id='second'") < 11 {
				t.Fatal("skipped slots")
			}
			return
		}
		time.Sleep(40 * time.Millisecond)
	}
	<-done
	t.Fatal("batch of one never caught up")
}

func TestTriggerCapacityLoop(t *testing.T) {
	b, slow, _ := triggerLab(t)
	d := store.Trigger{ID: "busy", Kind: "interval", Seconds: 1, Batch: 1, Limit: 1, From: time.Now().UTC().Truncate(time.Second).Add(-12 * time.Second), Release: slow, Input: store.Object{"text": "ok"}}
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	h, err := b.prepareTrigger(ctx, d, nil)
	check(t, err)
	done := make(chan struct{})
	go func() { defer close(done); h.loop(ctx) }()
	defer func() { cancel(); <-done }()
	// The previous one-second capacity delay cannot start eight serial runs
	// in six seconds. Make each slot stay busy past the first retry.
	for i := 1; i <= 8; i++ {
		var run string
		for run == "" {
			check(t, ctx.Err())
			if testSQL(t, b, "SELECT count(*) FROM wf.trigger_firing WHERE trigger_id='busy'") < i {
				time.Sleep(20 * time.Millisecond)
				continue
			}
			check(t, pgx.BeginFunc(ctx, b.DB.Pool, func(tx pgx.Tx) error {
				if _, err := tx.Exec(ctx, "SELECT set_config('wf.tenant',$1,true),set_config('wf.ns','lab',true)", b.Service.Tenant); err != nil {
					return err
				}
				return tx.QueryRow(ctx, "SELECT id FROM wf.runs WHERE state='RUNNING'").Scan(&run)
			}))
		}
		time.Sleep(100 * time.Millisecond)
		_, err = b.DB.Action(ctx, b.Service, rand.Text(), run, "cancel", "test", 1)
		check(t, err)
	}
}
