package transport

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/nats-io/nats.go/jetstream"

	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/registry"
	"example.com/tessora/internal/store"
)

// AgentHandler keeps broker and SQL credentials on the scheduler. Workers
// receive only a scoped projection and one expiring command capability.
func (b Broker) AgentHandler(ctx context.Context, sessions map[string]string) (http.Handler, error) {
	if _, err := registry.Agents(); err != nil {
		return nil, err
	}
	subject := store.AgentSubject(b.Service)
	consumer, err := b.JS.CreateOrUpdateConsumer(ctx, "AGENTS", jetstream.ConsumerConfig{Durable: "agent-" + strings.ReplaceAll(subject, ".", "-"), FilterSubject: subject, AckPolicy: jetstream.AckExplicitPolicy, AckWait: time.Minute, MaxAckPending: 16})
	if err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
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
			} else {
				if c.Manifest != registry.AgentDigest {
					reject(w, 403, "ACCESS_DENIED")
					return
				}
				msg, e := consumer.Next(jetstream.FetchMaxWait(time.Second))
				if errors.Is(e, jetstream.ErrNoMessages) || errors.Is(e, context.DeadlineExceeded) {
					json.NewEncoder(w).Encode(store.Object{"idle": true})
					return
				}
				if e != nil {
					reject(w, 503, "UNAVAILABLE")
					return
				}
				var event struct{ ID, Turn, Stage string }
				if json.Unmarshal(msg.Data(), &event) != nil || event.ID == "" || event.ID != msg.Headers().Get("Nats-Msg-Id") || event.Turn == "" || msg.Subject() != subject || (event.Stage != "model" && event.Stage != "tool") {
					msg.Term()
					reject(w, 422, "INVALID_SCHEMA")
					return
				}
				out, err = b.DB.ClaimAgent(r.Context(), p, key, event.Turn, event.Stage)
				if err == nil || err == store.ErrStale {
					msg.Ack()
				} else {
					msg.NakWithDelay(time.Second)
				}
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
	return mux, nil
}
