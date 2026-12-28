// Package sdk hosts the M1 Go worker. It has no database connection.
package sdk

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"example.com/tessora/sdk/go/pack"
	"io"
	"net/http"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"example.com/tessora/internal/registry"
	"example.com/tessora/internal/telemetry"
)

type Resources struct{ CPUMillis, MemoryMiB, Slots int }
type Capacity struct {
	mu   sync.Mutex
	Free Resources
}

func (c *Capacity) Reserve(r Resources) (func(), bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if r.CPUMillis <= 0 || r.MemoryMiB <= 0 || r.Slots <= 0 || r.CPUMillis > c.Free.CPUMillis || r.MemoryMiB > c.Free.MemoryMiB || r.Slots > c.Free.Slots {
		return nil, false
	}
	c.Free.CPUMillis -= r.CPUMillis
	c.Free.MemoryMiB -= r.MemoryMiB
	c.Free.Slots -= r.Slots
	return sync.OnceFunc(func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.Free.CPUMillis += r.CPUMillis
		c.Free.MemoryMiB += r.MemoryMiB
		c.Free.Slots += r.Slots
	}), true
}

type Object = map[string]any

type execution struct {
	output Object
	ok     bool
}

// Send one outcome even on panic or Goexit. Panic values stay local.
func (w Worker) invoke(ctx context.Context, input Object, done chan<- execution) {
	var result execution
	defer func() {
		if recover() != nil {
			result = execution{}
		}
		done <- result
	}()
	output, err := w.execute(ctx, input)
	if err == nil && ctx.Err() == nil && output != nil {
		result = execution{output, true}
	}
}

func (e execution) payload(cap registry.Capability) (string, Object) {
	if !e.ok || e.output == nil || cap.Outputs.Validate(e.output) != nil {
		return "failure", Object{}
	}
	return "success", e.output
}

func Echo(s string) Object   { return Object{"text": s} }
func Length(s string) Object { return Object{"length": utf8.RuneCountInString(s)} }

// WithTask binds one pure handler to its contract-specific routing identity.
func (w Worker) WithTask(t pack.Task, fn func(context.Context, Object) (Object, error)) (Worker, error) {
	if !t.Valid() || fn == nil || w.Pool != "" && w.Pool != t.Pool() {
		return Worker{}, errors.New("invalid worker binding")
	}
	cat, e := registry.Extend([]pack.Task{t})
	if e != nil {
		return Worker{}, e
	}
	w.catalog = cat
	w.uses = t.Uses
	w.Pool = t.Pool()
	w.execute = fn
	return w, nil
}

// WithReleaseTask uses the same signed task identity as the host.
func (w Worker) WithReleaseTask(v pack.Verified, uses string, fn func(context.Context, Object) (Object, error)) (Worker, error) {
	t, _, digest, err := v.Binding(uses)
	permit := v.Permit()
	if err != nil || permit.Tenant != w.Tenant || permit.Namespace != w.Namespace || w.Pool != "" {
		return Worker{}, errors.New("release scope mismatch")
	}
	w, err = w.WithTask(t, fn)
	if err != nil {
		return Worker{}, err
	}
	cap := w.catalog.Providers[uses]
	cap.Digest = digest
	w.catalog.Providers[uses] = cap
	w.Pool = "dp_" + digest
	return w, nil
}

type Worker struct {
	catalog *registry.Catalog
	uses    string
	execute func(context.Context, Object) (Object, error)

	Client                                *http.Client
	JS                                    jetstream.JetStream
	Tenant, Namespace, Pool, Session, API string
	Capacity                              *Capacity
	DropFirst, Duplicate                  bool
}

type dispatch struct {
	ID, Tenant, Namespace, ExecutionID, TaskID, DispatchID, Pool, Kind, Capability string
	Input                                                                          Object
}
type lease struct {
	AttemptID string
	Epoch     int
	ExpiresAt time.Time
}

func (w Worker) call(ctx context.Context, path, key string, body Object, l *lease) (int, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return 0, err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "POST", w.API+"/v1/namespaces/"+w.Namespace+"/tasks/"+path, bytes.NewReader(data))
	if err != nil {
		return 0, err
	}
	req.Header = telemetry.Headers(ctx)
	req.Header.Set("Content-Type", "application/json")
	if w.Session != "" {
		req.Header.Set("Authorization", "Bearer "+w.Session)
	}
	req.Header.Set("Idempotency-Key", key)
	client := w.Client
	if client == nil {
		client = http.DefaultClient
	}
	res, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusConflict {
		// Old servers also returned 409 when their pack reader was fenced.
		// Only a definitive lease or key rejection disposes of the dispatch.
		var body struct{ Code string }
		if json.NewDecoder(io.LimitReader(res.Body, 4096)).Decode(&body) != nil || (body.Code != "STALE_LEASE" && body.Code != "KEY_REUSED") {
			return 0, errors.New("indeterminate lease conflict")
		}
	}
	if res.StatusCode != 200 {
		return res.StatusCode, errors.New("lease denied")
	}
	return 200, json.NewDecoder(res.Body).Decode(l)
}

func (w Worker) Run(ctx context.Context) error {
	return w.RunWhenReady(ctx, nil)
}

// ControlReady probes the lab service without sending a session token.
// Staging uses its own certificate-bound /worker-ready endpoint.
func (w Worker) ControlReady(ctx context.Context) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, w.API+"/ready", nil)
	if err != nil {
		return false
	}
	client := w.Client
	if client == nil {
		client = http.DefaultClient
	}
	res, err := client.Do(req)
	if err != nil {
		return false
	}
	res.Body.Close()
	return res.StatusCode == http.StatusOK
}

// RunWhenReady checks this worker's control endpoint before every pull,
// including after a claim NAK. A retired host must leave the shared durable
// available to peers. The server still checks authority at claim time.
func (w Worker) RunWhenReady(ctx context.Context, ready func(context.Context) bool) error {
	if w.catalog != nil {
		if w.Pool != "dp_"+w.catalog.Providers[w.uses].Digest {
			return errors.New("worker pool mismatch")
		}
	} else if w.Pool != "length" && w.Pool != "echo" {
		return errors.New("unregistered pool")
	}
	if _, err := registry.Development(); err != nil {
		return err
	}
	c, err := w.JS.Consumer(ctx, "WORK", "work-"+w.Tenant+"-"+w.Pool)
	if err != nil {
		return err
	}
	for ctx.Err() == nil {
		if ready != nil {
			probe, stop := context.WithTimeout(ctx, 2*time.Second)
			ok := ready(probe)
			stop()
			if !ok {
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(time.Second):
				}
				continue
			}
		}
		release, ok := w.Capacity.Reserve(Resources{50, 32, 1})
		if !ok {
			return errors.New("NO_CAPACITY")
		}
		msg, err := c.Next(jetstream.FetchMaxWait(time.Second))
		if err == nil {
			if ctx.Err() != nil {
				_ = msg.Nak()
			} else {
				active, cancel := context.WithTimeout(context.WithoutCancel(ctx), 45*time.Second)
				w.handle(active, msg)
				cancel()
			}
		}
		release()
		if err != nil && !errors.Is(err, jetstream.ErrNoMessages) && !errors.Is(err, jetstream.ErrConsumerDeleted) {
			if ctx.Err() == nil {
				time.Sleep(100 * time.Millisecond)
			}
		}
		if errors.Is(err, jetstream.ErrConsumerDeleted) {
			return err
		}
	}
	return ctx.Err()
}

func (w Worker) handle(ctx context.Context, msg jetstream.Msg) {
	ctx, span := telemetry.Receive(ctx, http.Header(msg.Headers()), "worker.task")
	defer span.End()
	expected := w.uses
	cat := w.catalog
	if cat == nil {
		cat, _ = registry.Development()
		expected = "text." + w.Pool + "@1.0.0"
	}
	var d dispatch
	if !registry.Decode("message", msg.Data(), &d) || d.Kind != "dispatch" || d.Tenant != w.Tenant || d.Namespace != w.Namespace || d.Pool != w.Pool ||
		d.Capability != expected || d.ID != d.DispatchID || msg.Subject() != "cmd.v1."+w.Tenant+"."+w.Pool+".pure" || msg.Headers().Get("Nats-Msg-Id") != d.ID {
		msg.Term()
		return
	}
	cap := cat.Providers[d.Capability]
	if cap.Inputs.Validate(d.Input) != nil {
		msg.Term()
		return
	}
	key, _ := registry.Digest([]string{d.DispatchID, w.Session})
	var l lease
	status, err := w.call(ctx, d.TaskID+"/claim", key, Object{"dispatchId": d.DispatchID}, &l)
	if err != nil {
		if status == 409 || status == 404 {
			msg.Ack()
		} else {
			msg.NakWithDelay(time.Second)
		}
		return
	}
	if !time.Now().Before(l.ExpiresAt) || w.DropFirst && l.Epoch == 1 {
		msg.Ack()
		return
	}

	work, compute := telemetry.Start(ctx, "worker.execute")
	defer compute.End()
	work, cancel := context.WithCancel(work)
	defer cancel()
	initialLease := l
	done := make(chan execution, 1)
	go func() {
		if w.execute != nil {
			w.invoke(w.inputContext(work, d, initialLease), d.Input, done)
			return
		}
		text := d.Input["text"].(string)
		if w.Pool == "length" {
			done <- execution{Length(text), true}
		} else {
			done <- execution{Echo(text), true}
		}
	}()
	ticker := time.NewTicker(20 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-work.Done():
			return
		case <-ticker.C:
			if _, err := w.call(work, d.TaskID+"/renew", rand.Text(), Object{"attemptId": l.AttemptID, "epoch": l.Epoch}, &l); err != nil {
				return
			}
			msg.InProgress()
		case result := <-done:
			if work.Err() != nil {
				return
			}
			status, output := result.payload(cap)
			if !time.Now().Before(l.ExpiresAt) {
				return
			}
			id := l.AttemptID
			envelope := Object{"id": id, "kind": "result", "version": 1, "tenant": d.Tenant, "namespace": d.Namespace, "pool": d.Pool, "executionId": d.ExecutionID, "taskId": d.TaskID, "dispatchId": d.DispatchID, "attemptId": l.AttemptID, "epoch": l.Epoch, "status": status, "payload": output}
			data, err := json.Marshal(envelope)
			if err != nil || len(data) > 65536 {
				envelope["status"] = "failure"
				envelope["payload"] = Object{}
				data, err = json.Marshal(envelope)
			}
			if err != nil || len(data) > 65536 {
				return
			}
			copies := 1
			if w.Duplicate {
				copies = 2
			}
			for range copies {
				if work.Err() != nil {
					return
				}
				if _, err = w.JS.PublishMsg(work, &nats.Msg{Subject: "evt.v1." + w.Tenant + "." + w.Pool + ".result", Data: data, Header: nats.Header(telemetry.Headers(work))}, jetstream.WithMsgID(id)); err != nil {
					return
				}
			}
			msg.DoubleAck(work)
			return
		}
	}
}
