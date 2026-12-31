package transport

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/registry"
	"example.com/tessora/internal/runtime"
	"example.com/tessora/internal/store"
)

// AgentDesk hands out agent turns, for the HTTP binding and for the Runtime
// protocol. It keeps broker and SQL credentials on the scheduler. Workers
// receive only a scoped projection and one expiring command capability.
type AgentDesk struct {
	b        Broker
	consumer jetstream.Consumer
	digest   string
	subject  string
}

var errAgentQueue = errors.New("UNAVAILABLE")

func (b Broker) AgentDesk(ctx context.Context) (*AgentDesk, error) {
	digest, err := b.DB.Pack.AgentDigest()
	if err != nil {
		return nil, err
	}
	subject := store.AgentSubject(b.Service)
	consumer, err := b.JS.CreateOrUpdateConsumer(ctx, "AGENTS", jetstream.ConsumerConfig{Durable: "agent-" + strings.ReplaceAll(subject, ".", "-"), FilterSubject: subject, AckPolicy: jetstream.AckExplicitPolicy, AckWait: time.Minute, MaxAckPending: 16})
	if err != nil {
		return nil, err
	}
	return &AgentDesk{b: b, consumer: consumer, digest: digest, subject: subject}, nil
}

// AgentHandler serves the HTTP binding alone.
func (b Broker) AgentHandler(ctx context.Context, sessions map[string]string) (http.Handler, error) {
	d, err := b.AgentDesk(ctx)
	if err != nil {
		return nil, err
	}
	return d.Handler(sessions), nil
}

// claim takes the next waiting turn for p. A nil job without an error means
// that nothing waits.
func (d *AgentDesk) claim(ctx context.Context, p store.Principal, key, manifest string) (store.Object, error) {
	if manifest != d.digest {
		return nil, store.ErrDenied
	}
	msg, e := d.consumer.Next(jetstream.FetchMaxWait(time.Second))
	// A pull that ends with no message reports a timeout.
	if errors.Is(e, nats.ErrTimeout) || errors.Is(e, jetstream.ErrNoMessages) || errors.Is(e, context.DeadlineExceeded) {
		return nil, nil
	}
	if e != nil {
		return nil, errAgentQueue
	}
	var event struct{ ID, Turn, Stage string }
	if json.Unmarshal(msg.Data(), &event) != nil || event.ID == "" || event.ID != msg.Headers().Get("Nats-Msg-Id") || event.Turn == "" || msg.Subject() != d.subject || (event.Stage != "model" && event.Stage != "tool") {
		msg.Term()
		return nil, kernel.ErrInput
	}
	out, err := d.b.DB.ClaimAgent(ctx, p, key, event.Turn, event.Stage)
	if err == nil || err == store.ErrStale {
		msg.Ack()
	} else {
		msg.NakWithDelay(time.Second)
	}
	return out, err
}

// agent answers the two operations of an agent worker's relay. The agent
// is the subject's worker token, which the broker lets only that agent's
// identity publish. Nothing in the body selects it. A relay has no session.
func (s RuntimeService) agent(ctx context.Context, a runtime.Address, r runtime.Request) (any, error) {
	_, pool := s.Workers[a.Worker]
	if s.Desk == nil || pool || !slices.Contains(s.Agents, a.Worker) || a.Session != "" || a.Tenant != s.Service.Tenant || a.Namespace != s.Service.Namespace {
		return nil, store.ErrDenied
	}
	if len(r.Path) != 0 {
		return nil, kernel.ErrInput
	}
	p := s.Desk.b.Service
	p.Actor, p.Role, p.Pool = a.Worker, "agent", ""
	if p.Tenant != a.Tenant || p.Namespace != a.Namespace {
		return nil, store.ErrDenied
	}
	if r.Operation == "agent_complete" {
		var c store.AgentCommand
		if !registry.Decode("completeAgent", r.Body, &c) {
			return nil, kernel.ErrInput
		}
		out, err := s.Desk.b.DB.CompleteAgent(ctx, p, r.RequestID, c)
		if err == kernel.ErrConflict {
			return nil, &runtime.Error{Status: 409, Code: err.Error(), Message: http.StatusText(409)}
		}
		return out, err
	}
	var c store.AgentCommand
	if !registry.Decode("claimAgent", r.Body, &c) {
		return nil, kernel.ErrInput
	}
	job, err := s.Desk.claim(ctx, p, r.RequestID, c.Manifest)
	if err == nil && job == nil {
		job = store.Object{"idle": true}
	}
	return job, err
}

func (d *AgentDesk) Handler(sessions map[string]string) http.Handler {
	b := d.b
	mux := new(apiMux)
	for path, op := range map[string]string{"claim": "claimAgent", "complete": "completeAgent"} {
		mux.HandleFunc("POST /v1/namespaces/{namespace}/agent/"+path, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
			actor := sessions[token]
			if !ok || token == "" || actor == "" {
				reject(w, 401, "UNAUTHENTICATED")
				return
			}
			p := b.Service
			p.Actor = actor
			p.Role = "agent"
			if p.Namespace != r.PathValue("namespace") {
				reject(w, 404, "HIDDEN_RESOURCE")
				return
			}
			key := r.Header.Get("Idempotency-Key")
			var c store.AgentCommand
			data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
			if err != nil || key == "" || !registry.Decode(op, data, &c) {
				reject(w, 422, "INVALID_SCHEMA")
				return
			}
			var out store.Object
			if op == "completeAgent" {
				out, err = b.DB.CompleteAgent(r.Context(), p, key, c)
			} else if out, err = d.claim(r.Context(), p, key, c.Manifest); err == nil && out == nil {
				out = store.Object{"idle": true}
			}
			switch err {
			case nil:
				json.NewEncoder(w).Encode(out)
			case store.ErrStale, store.ErrReused, kernel.ErrConflict:
				reject(w, 409, err.Error())
			case kernel.ErrInput:
				reject(w, 422, err.Error())
			case store.ErrDenied:
				reject(w, 403, err.Error())
			default:
				reject(w, 503, "UNAVAILABLE")
			}
		})
	}
	return mux
}
