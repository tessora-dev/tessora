package transport

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/store"
	"example.com/tessora/sdk/go/trigger"
)

type triggerHost struct {
	db       store.Store
	scope    store.Principal
	def      store.Trigger
	key      []byte
	consumer jetstream.Consumer
}

func (b Broker) prepareTrigger(ctx context.Context, d store.Trigger, read func(string) ([]byte, error)) (*triggerHost, error) {
	p := b.Service
	if !d.Address(p).Valid() || p.Pool != "" {
		return nil, store.ErrDenied
	}
	p.Actor, p.Role = "trigger-"+d.ID, "trigger"
	h := &triggerHost{scope: p, db: b.DB}
	switch d.Kind {
	case "webhook", "custom", "jetstream":
		raw, err := read("trigger-" + d.ID)
		if err != nil || len(raw) != 32 {
			return nil, store.ErrDenied
		}
		h.key = append([]byte(nil), raw...)
		d.KeyHash = fmt.Sprintf("%x", sha256.Sum256(raw))
	}
	h.def = d
	if err := b.DB.InstallTrigger(ctx, p, d); err != nil {
		return nil, err
	}
	if d.Kind == "jetstream" {
		subject := d.Address(p).Subject()
		name := fmt.Sprintf("TR_%x", sha256.Sum256([]byte(subject)))
		replicas := b.StreamReplicas
		if replicas == 0 {
			replicas = 1
		}
		if replicas != 1 && replicas != 3 {
			return nil, store.ErrDenied
		}
		if err := b.createStream(ctx, jetstream.StreamConfig{Name: name, Subjects: []string{subject}, Storage: jetstream.FileStorage, Replicas: replicas, Retention: jetstream.WorkQueuePolicy, Discard: jetstream.DiscardNew, MaxBytes: 64 << 20, MaxMsgSize: trigger.MaxBytes + 1024}); err != nil {
			return nil, err
		}
		c, err := b.JS.CreateConsumer(ctx, name, jetstream.ConsumerConfig{Durable: "start", FilterSubject: subject, AckPolicy: jetstream.AckExplicitPolicy, AckWait: 30 * time.Second, MaxDeliver: -1, MaxAckPending: 32})
		if err != nil {
			return nil, err
		}
		cfg := c.CachedInfo().Config
		if cfg.FilterSubject != subject || len(cfg.FilterSubjects) != 0 || cfg.AckPolicy != jetstream.AckExplicitPolicy || cfg.MaxDeliver != -1 || cfg.DeliverPolicy != jetstream.DeliverAllPolicy {
			return nil, store.ErrDenied
		}
		h.consumer = c
	}
	return h, nil
}

// MountTriggers starts no consumers until the entire trusted configuration validates.
func (b Broker) MountTriggers(ctx context.Context, mux *http.ServeMux, defs []store.Trigger, read func(string) ([]byte, error)) error {
	if len(defs) == 0 || len(defs) > 64 {
		return kernel.ErrInput
	}
	hosts := map[string]*triggerHost{}
	for _, d := range defs {
		if hosts[d.ID] != nil {
			return kernel.ErrInput
		}
		h, err := b.prepareTrigger(ctx, d, read)
		if err != nil {
			return err
		}
		hosts[d.ID] = h
	}
	for _, h := range hosts {
		switch h.def.Kind {
		case "webhook", "custom":
			mux.Handle("POST "+h.def.Address(h.scope).Path(), h)
		default:
			go h.loop(ctx)
		}
	}
	return nil
}
func (h *triggerHost) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" || r.URL.Path != h.def.Address(h.scope).Path() {
		w.WriteHeader(404)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, trigger.MaxBytes))
	if err != nil {
		w.WriteHeader(413)
		return
	}
	e, err := h.def.Address(h.scope).Decode(body, r.Header, h.key, time.Now())
	if err != nil {
		w.WriteHeader(401)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	run, err := h.db.FireTrigger(ctx, h.scope, h.def, &e)
	switch {
	case err == nil:
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(run)
	case errors.Is(err, store.ErrLimit):
		w.Header().Set("Retry-After", "2")
		w.WriteHeader(429)
	case errors.Is(err, store.ErrReused):
		w.WriteHeader(409)
	case errors.Is(err, kernel.ErrInput):
		w.WriteHeader(422)
	default:
		w.WriteHeader(503)
	}
}

// A full batch may leave overdue slots. Yield briefly before draining more.
func (h *triggerHost) sweep(ctx context.Context) (bool, error) {
	for range h.def.Batch {
		run, err := h.db.FireTrigger(ctx, h.scope, h.def, nil)
		if err != nil || run.ID == "" {
			return false, err
		}
	}
	return true, nil
}
func (h *triggerHost) receive(ctx context.Context, m jetstream.Msg) error {
	meta, err := m.Metadata()
	if err != nil {
		return err
	}
	addr := h.def.Address(h.scope)
	if m.Subject() != addr.Subject() {
		return store.ErrDenied
	}
	e, err := addr.Decode(m.Data(), http.Header(m.Headers()), h.key, meta.Timestamp)
	if err == nil {
		_, err = h.db.FireTrigger(ctx, h.scope, h.def, &e)
		if err == nil {
			return m.DoubleAck(ctx)
		}
	}
	if errors.Is(err, trigger.ErrEvent) || errors.Is(err, store.ErrReused) || errors.Is(err, kernel.ErrInput) {
		// Log only a correlation digest. Terminate malformed deliveries. Conflicting
		// IDs also have a SQL quarantine record committed before disposition.
		digest := sha256.Sum256(m.Data())
		log.Printf("trigger %s rejected message %d digest %s", h.def.ID, meta.Sequence.Stream, hex.EncodeToString(digest[:]))
		return m.Term()
	}
	if nak := m.NakWithDelay(2 * time.Second); nak != nil {
		return nak
	}
	return err
}
func (h *triggerHost) loop(ctx context.Context) {
	for ctx.Err() == nil {
		started := time.Now()
		var err error
		if h.consumer == nil {
			c, cancel := context.WithTimeout(ctx, 10*time.Second)
			full, e := h.sweep(c)
			err = e
			cancel()
			if full {
				select {
				case <-ctx.Done():
					return
				case <-time.After(25 * time.Millisecond):
					continue
				}
			}
		} else {
			var m jetstream.Msg
			m, err = h.consumer.Next(jetstream.FetchMaxWait(time.Second))
			if errors.Is(err, nats.ErrTimeout) {
				continue
			}
			if err == nil {
				c, cancel := context.WithTimeout(ctx, 10*time.Second)
				err = h.receive(c, m)
				cancel()
				if err == nil {
					continue
				}
			}
		}
		if err != nil && !errors.Is(err, store.ErrLimit) {
			log.Printf("trigger %s delayed", h.def.ID)
		}
		delay := time.Second
		if errors.Is(err, store.ErrLimit) {
			// Do not cap a one-second schedule at one start per second when
			// short-lived runs briefly occupy its final slot.
			delay = 200 * time.Millisecond
		} else if err == nil {
			delay = max(time.Second-time.Since(started), 25*time.Millisecond)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
	}
}
