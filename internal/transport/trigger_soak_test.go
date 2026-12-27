package transport

import (
	"fmt"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"example.com/tessora/internal/store"
	"example.com/tessora/sdk/go/trigger"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

func TestTriggerBrokerRotate(t *testing.T) {
	b, _, fast := triggerLab(t)
	ctx := t.Context()
	d := store.Trigger{ID: "events", Kind: "jetstream", Release: fast, Limit: 1, Version: 1}
	h, err := b.prepareTrigger(ctx, d, eventKey)
	check(t, err)
	addr := d.Address(h.scope)
	raw, hdr, err := addr.Encode(trigger.Event{ID: "one", Input: obj{"text": "ok"}}, h.key, time.Now())
	check(t, err)
	push := func() {
		_, err := b.JS.PublishMsg(ctx, &nats.Msg{Subject: addr.Subject(), Data: raw, Header: nats.Header(hdr)})
		check(t, err)
	}
	pull := func() jetstream.Msg {
		msg, err := h.consumer.Next(jetstream.FetchMaxWait(3 * time.Second))
		check(t, err)
		return msg
	}
	push()
	d.Version++
	d.Previous = pinForTest(t, h)
	if _, err = b.prepareTrigger(ctx, d, eventKey); err == nil {
		t.Fatal("accepted backlog")
	}
	check(t, h.receive(ctx, pull()))
	h, err = b.prepareTrigger(ctx, d, eventKey)
	check(t, err)
	push()
	check(t, h.receive(ctx, pull()))
	if testSQL(t, b, "SELECT count(*) FROM wf.quarantine WHERE source='trigger-wire/events'") != 1 {
		t.Fatal("missing wire quarantine")
	}
	if testSQL(t, b, "SELECT count(*) FROM wf.runs") != 1 {
		t.Fatal("duplicate")
	}
}
func TestTriggerSoak(t *testing.T) {
	if os.Getenv("TESSORA_TRIGGER_SOAK") != "1" {
		t.Skip("optional sustained load")
	}
	for _, name := range []string{"alpha", "beta"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b, _, fast := triggerLab(t)
			ctx := t.Context()
			start := time.Now()
			switched := false
			count := 0
			duplicates := 0
			web := store.Trigger{ID: "web", Kind: "custom", Release: fast, Limit: 2, Quota: 2, Version: 1}
			js := web
			js.Kind = "jetstream"
			js.ID = "js"
			var w, h *triggerHost
			reopen := func() {
				var err error
				w, err = b.prepareTrigger(ctx, web, eventKey)
				check(t, err)
				h, err = b.prepareTrigger(ctx, js, eventKey)
				check(t, err)
			}
			reopen()
			addr := js.Address(h.scope)
			for time.Since(start) < time.Minute {
				if !switched && time.Since(start) >= 30*time.Second {
					reopen()
					switched = true
				}
				e := trigger.Event{ID: fmt.Sprint(count), Input: obj{"text": name}}
				req, err := web.Address(w.scope).Request(ctx, "http://localhost", e, w.key, time.Now())
				check(t, err)
				rec := httptest.NewRecorder()
				w.ServeHTTP(rec, req)
				if rec.Code != 200 {
					t.Fatal(rec.Code)
				}
				raw, hdr, err := addr.Encode(e, h.key, time.Now())
				check(t, err)
				_, err = b.JS.PublishMsg(ctx, &nats.Msg{Subject: addr.Subject(), Data: raw, Header: nats.Header(hdr)})
				check(t, err)
				m, err := h.consumer.Next(jetstream.FetchMaxWait(4 * time.Second))
				check(t, err)
				if count%25 == 0 {
					a, err := h.deliver(t, e)
					check(t, err)
					check(t, m.Nak())
					m, err = h.consumer.Next(jetstream.FetchMaxWait(4 * time.Second))
					check(t, err)
					meta, err := m.Metadata()
					check(t, err)
					if meta.NumDelivered != 2 || a.ID == "" {
						t.Fatal(meta)
					}
					duplicates++
				}
				check(t, h.receive(ctx, m))
				count++
				time.Sleep(25 * time.Millisecond)
			}
			if !switched || count < 300 || testSQL(t, b, "SELECT count(*) FROM wf.runs") != 2*count || testSQL(t, b, "SELECT count(*) FROM wf.runs WHERE state='COMPLETED' AND input->>'text'=$1", name) != 2*count || testSQL(t, b, "SELECT count(*) FROM wf.trigger_firing") != 2*count {
				t.Fatal("missing, duplicated or crossed runs", count)
			}
			t.Logf("tenant %s duration %s HTTP %d JetStream %d committed-redeliveries %d completions %d", name, time.Since(start), count, count, duplicates, 2*count)
		})
	}
}

func TestTriggerDisabledBacklog(t *testing.T) {
	b, _, fast := triggerLab(t)
	ctx := t.Context()
	d := store.Trigger{ID: "paused", Kind: "jetstream", Release: fast, Limit: 1, Version: 1}
	h, err := b.prepareTrigger(ctx, d, eventKey)
	check(t, err)
	d.Previous = pinForTest(t, h)
	d.Version++
	h, err = b.prepareTrigger(ctx, d, eventKey)
	check(t, err)
	addr := d.Address(h.scope)
	raw, hdr, err := addr.Encode(trigger.Event{ID: "one", Input: obj{"text": "ok"}}, h.key, time.Now())
	check(t, err)
	_, err = b.JS.PublishMsg(ctx, &nats.Msg{Subject: addr.Subject(), Data: raw, Header: nats.Header(hdr)})
	check(t, err)
	admin, err := pgxpool.New(ctx, os.Getenv("TESSORA_TEST_ADMIN"))
	check(t, err)
	defer admin.Close()
	toggle := func(enable bool) {
		tag, err := admin.Exec(ctx, "UPDATE wf.trigger_cursor SET enabled=$1 WHERE tenant=$2 AND ns=$3 AND id=$4", enable, h.scope.Tenant, h.scope.Namespace, d.ID)
		check(t, err)
		if tag.RowsAffected() != 1 {
			t.Fatal("missing cursor")
		}
	}
	toggle(false)
	h, err = b.prepareTrigger(ctx, d, eventKey)
	check(t, err)
	msg, err := h.consumer.Next(jetstream.FetchMaxWait(4 * time.Second))
	check(t, err)
	if h.receive(ctx, msg) == nil || testSQL(t, b, "SELECT count(*) FROM wf.runs") != 0 {
		t.Fatal("disabled trigger consumed event")
	}
	toggle(true)
	msg, err = h.consumer.Next(jetstream.FetchMaxWait(5 * time.Second))
	check(t, err)
	info, err := msg.Metadata()
	check(t, err)
	if info.NumDelivered != 2 || info.Sequence.Stream != 1 {
		t.Fatal("not original message")
	}
	check(t, h.receive(ctx, msg))
	if testSQL(t, b, "SELECT count(*) FROM wf.runs") != 1 {
		t.Fatal("message lost")
	}
}
