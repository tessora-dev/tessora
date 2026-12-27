package transport

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/gowebpki/jcs"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/store"
	"example.com/tessora/sdk/go/trigger"
)

const maxTriggerRequests = 16

type triggerHost struct {
	successor *triggerHost
	ingress   chan struct{}
	db        store.Store
	scope     store.Principal
	def       store.Trigger
	key       []byte
	consumer  jetstream.Consumer
	stream    jetstream.Stream
	read      func(string) ([]byte, error)
}

func (b Broker) prepareTrigger(ctx context.Context, d store.Trigger, read func(string) ([]byte, error)) (*triggerHost, error) {
	h, err := b.configureTrigger(ctx, d, read)
	if err != nil {
		return nil, err
	}
	if err = b.DB.InstallTrigger(ctx, h.scope, h.def); err != nil {
		return nil, err
	}
	return h, nil
}

func (b Broker) configureTrigger(ctx context.Context, d store.Trigger, read func(string) ([]byte, error)) (*triggerHost, error) {
	p := b.Service
	if !d.Address(p).Valid() || p.Pool != "" {
		return nil, store.ErrDenied
	}
	p.Actor, p.Role = "trigger-"+d.ID, "trigger"
	h := &triggerHost{scope: p, db: b.DB, def: d, read: read}
	switch d.Kind {
	case "webhook", "custom", "jetstream":
		if err := h.loadKeys(ctx); err != nil {
			return nil, err
		}
		d = h.def
	}
	h.def = d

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
		h.stream, err = b.JS.Stream(ctx, name)
		if err != nil {
			return nil, err
		}
		if d.Previous != "" && !d.Managed() {
			// An already active version can resume with pending deliveries. For
			// rotation require a quiesced stream before advancing the current pin.
			if err := b.DB.CheckTriggerVersion(ctx, p, d); err != nil {
				info, e := b.JS.Stream(ctx, name)
				if e != nil {
					return nil, e
				}
				state, e := info.Info(ctx)
				if e != nil {
					return nil, e
				}
				if state.State.Msgs != 0 {
					return nil, kernel.ErrConflict
				}
			}
		}
	}
	return h, nil
}

// MountTriggers starts no consumers until the entire trusted configuration validates.
func (b Broker) MountTriggers(ctx context.Context, mux *http.ServeMux, defs []store.Trigger, read func(string) ([]byte, error)) error {
	if len(defs) == 0 || len(defs) > 64 {
		return kernel.ErrInput
	}
	hosts := map[string]*triggerHost{}
	ingress := make(chan struct{}, maxTriggerRequests)
	var rules []store.Trigger
	for _, d := range defs {
		if hosts[d.ID] != nil {
			return kernel.ErrInput
		}
		h, err := b.configureTrigger(ctx, d, read)
		if err != nil {
			return err
		}
		h.ingress = ingress
		hosts[d.ID] = h
		rules = append(rules, h.def)
	}
	if err := b.DB.InstallTriggers(ctx, hosts[defs[0].ID].scope, rules); err != nil {
		return err
	}
	for _, h := range hosts {
		mux.HandleFunc("POST /trigger-control/v1/"+h.def.ID, h.control)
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
	// One lane per mounted tenant and namespace, shared by all webhook rules.
	// Shed before reading the request or acquiring a database connection.
	if h.ingress != nil {
		select {
		case h.ingress <- struct{}{}:
			lane := h.ingress
			defer func() { <-lane }()
		default:
			w.Header().Set("Retry-After", "2")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, trigger.MaxBytes))
	if err != nil {
		w.WriteHeader(413)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	at := time.Now()
	h = h.selectHost(ctx, body, r.Header, at)
	e, f, _, err := h.decode(ctx, body, r.Header, at)
	if err != nil {
		if errors.Is(err, trigger.ErrEvent) {
			w.WriteHeader(401)
		} else {
			w.WriteHeader(503)
		}
		return
	}
	run, err := h.db.FireVerified(ctx, h.scope, h.def, &e, f)
	switch {
	case err == nil:
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(run)
	case errors.Is(err, store.ErrLimit):
		w.Header().Set("Retry-After", "2")
		w.WriteHeader(429)
	case errors.Is(err, store.ErrReused):
		w.WriteHeader(409)
	case errors.Is(err, store.ErrFiltered):
		w.WriteHeader(204)
	case errors.Is(err, store.ErrDead), errors.Is(err, kernel.ErrInput):
		w.WriteHeader(422)
	default:
		w.WriteHeader(503)
	}
}

// A full batch may leave overdue slots. Yield briefly before draining more.
func (h *triggerHost) sweep(ctx context.Context) (bool, error) {
	for range h.def.Batch {
		run, err := h.db.FireTrigger(ctx, h.scope, h.def, nil)
		if errors.Is(err, store.ErrFiltered) || errors.Is(err, store.ErrDead) {
			continue
		}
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
	h = h.selectHost(ctx, m.Data(), http.Header(m.Headers()), meta.Timestamp)
	e, f, gen, err := h.decode(ctx, m.Data(), http.Header(m.Headers()), meta.Timestamp)
	if err == nil {
		_, err = h.db.FireVerified(ctx, h.scope, h.def, &e, f)
		if err == nil || errors.Is(err, store.ErrFiltered) {
			return m.DoubleAck(ctx)
		}
	}
	if errors.Is(err, trigger.ErrEvent) {
		if stale := h.db.QuarantineTrigger(ctx, h.scope, h.def, gen, fmt.Sprint(meta.Sequence.Stream), fmt.Sprintf("%x", sha256.Sum256(m.Data()))); stale != nil {
			return m.NakWithDelay(2 * time.Second)
		}
	}
	if errors.Is(err, store.ErrDead) || errors.Is(err, trigger.ErrEvent) || errors.Is(err, store.ErrReused) || errors.Is(err, kernel.ErrInput) {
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
		} else if !h.canPull(ctx) {
			err = store.ErrDenied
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

// A control request uses a real scoped session, never a sender MAC or
// browser cookie. The route picks its configured rule, tenant and namespace.
func (h *triggerHost) control(w http.ResponseWriter, r *http.Request) {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || token == "" || len(r.Header.Values("Authorization")) != 1 {
		w.WriteHeader(401)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, trigger.MaxBytes+2048))
	if err != nil {
		w.WriteHeader(413)
		return
	}
	var cmd store.TriggerCommand
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if _, err = jcs.Transform(body); err != nil || dec.Decode(&cmd) != nil || dec.Decode(new(any)) != io.EOF {
		w.WriteHeader(422)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	cmd.Probe = h.probe(cmd.Action)
	v, err := h.db.TriggerControl(ctx, h.scope, store.Credentials{Token: token}, h.def, cmd)
	switch {
	case err == nil:
		if status, ok := v.(store.Object); ok && cmd.Action == "status" && h.consumer != nil {
			info, e := h.consumer.Info(ctx)
			if e != nil {
				w.WriteHeader(503)
				return
			}
			status["pending"] = info.NumPending
			status["unacked"] = info.NumAckPending
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	case errors.Is(err, store.ErrUnauthenticated):
		w.WriteHeader(401)
	case errors.Is(err, store.ErrDenied), errors.Is(err, store.ErrHidden):
		w.WriteHeader(403)
	case errors.Is(err, kernel.ErrInput):
		w.WriteHeader(422)
	case errors.Is(err, store.ErrLimit):
		w.WriteHeader(429)
	case errors.Is(err, kernel.ErrConflict), errors.Is(err, store.ErrReused):
		w.WriteHeader(409)
	default:
		w.WriteHeader(503)
	}
}
