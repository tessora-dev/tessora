package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/nats-io/nats.go"
)

// AgentRelay is the sidecar of an agent worker. It forwards the worker's two
// commands to the Controller over NATS, so that the worker holds no broker
// credential and calls nothing outside its pod. It keeps no state: the
// Controller's lease on a turn is the only authority. It registers nothing,
// so the Controller can neither pause nor drain it.
type AgentRelay struct {
	NC *nats.Conn
	// Agent is the worker's name, which is also its broker identity.
	Tenant, Namespace, Agent, Instance string
	// Token returns the current bearer token. An empty token admits nobody.
	Token func() string
}

// AgentSubjects are the only subjects that the broker identity of an agent
// worker's sidecar needs: its two requests and their replies. It has no
// session, so the session token is always boot.
func AgentSubjects(tenant, namespace, agent string) (publish, subscribe []string) {
	root := Address{Tenant: tenant, Namespace: namespace, Worker: agent, Instance: "*"}.root()
	return []string{root + ".rpc.agent_claim", root + ".rpc.agent_complete"}, []string{root + ".reply.*"}
}

// requestID turns the worker's idempotency key into a request ID. The same
// key gives the same ID, so a repeated command is one command.
func requestID(key string) string {
	sum := sha256.Sum256([]byte(key))
	return "a" + hex.EncodeToString(sum[:20])
}

// Call sends one command, agent_claim or agent_complete, and returns the
// Controller's answer. It sends once: a claim that is repeated after a lost
// answer would take a second turn.
func (a AgentRelay) Call(ctx context.Context, op, key string, body json.RawMessage) (json.RawMessage, error) {
	c := Client{NC: a.NC, Address: Address{Tenant: a.Tenant, Namespace: a.Namespace, Worker: a.Agent, Instance: a.Instance}}
	var out json.RawMessage
	err := c.Call(ctx, op, requestID(key), nil, body, &out)
	return out, err
}

func (a AgentRelay) Handler() http.Handler {
	mux := http.NewServeMux()
	for path, op := range map[string]string{"claim": "agent_claim", "complete": "agent_complete"} {
		mux.HandleFunc("POST /v1/agent/"+path, bearer(a.Token, func(w http.ResponseWriter, r *http.Request) {
			key := r.Header.Get("Idempotency-Key")
			data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
			var body map[string]any
			if err != nil || key == "" || len(key) > 256 || json.Unmarshal(data, &body) != nil || body == nil {
				refuse(w, 400, "INVALID_REQUEST")
				return
			}
			out, err := a.Call(r.Context(), op, key, data)
			var refused *Error
			switch {
			case err == nil:
				answer(w, 200, out)
			case errors.As(err, &refused) && refused.Status >= 400 && refused.Status < 500:
				refuse(w, refused.Status, refused.Code)
			default:
				refuse(w, 503, "UNAVAILABLE")
			}
		}))
	}
	mux.HandleFunc("GET /v1/health", bearer(a.Token, func(w http.ResponseWriter, r *http.Request) {
		answer(w, 200, a.health())
	}))
	return mux
}

func (a AgentRelay) health() Health {
	h := Health{Live: true, Broker: "connected", State: "active"}
	if !a.NC.IsConnected() {
		h.Broker, h.State = "disconnected", "starting"
	}
	return h
}

// Probes serves the two answers that Kubernetes asks for. The relay is
// ready while it reaches the broker.
func (a AgentRelay) Probes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /live", func(http.ResponseWriter, *http.Request) {})
	mux.HandleFunc("GET /ready", func(w http.ResponseWriter, _ *http.Request) {
		if !a.NC.IsConnected() {
			w.WriteHeader(503)
		}
	})
	return mux
}

// Wait returns when the connection is closed for good or ctx ends.
func (a AgentRelay) Wait(ctx context.Context) error {
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
			if a.NC.IsClosed() {
				return errors.New("broker connection closed")
			}
		}
	}
}
