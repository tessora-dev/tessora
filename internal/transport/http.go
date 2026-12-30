package transport

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"example.com/tessora/internal/compiler"
	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/registry"
	"example.com/tessora/internal/store"
	"example.com/tessora/internal/workload"
)

type request struct {
	Graph                                                                     json.RawMessage
	LockDigest, ReleaseID, BusinessKey, Action, Reason, DispatchID, AttemptID string
	Revision, Epoch                                                           int
	Input                                                                     store.Object
}

// Handler serves the loopback M1 API using provisioned development sessions.
func Handler(db store.Store, sessions map[string]store.Principal) http.Handler {
	return executionHandler(db, func(r *http.Request) (store.Principal, bool) {
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		p, found := sessions[token]
		return p, ok && found && token != ""
	})
}

// StagingHandler accepts only certificate-bound principals of one deployed
// cell. A worker role is worker- followed by a pool of the configured Pack.
// The canary exercises synthetic workflows. It has no human or provider
// authority.
func StagingHandler(db store.Store, cell workload.Cell) http.Handler {
	pools := db.Pack.Pools()
	return executionHandler(db, func(r *http.Request) (store.Principal, bool) {
		if cell.Authorize(r, "canary") {
			return store.Principal{Tenant: cell.Tenant, Namespace: cell.Namespace, Actor: "canary"}, true
		}
		for _, pool := range pools {
			if role := "worker-" + pool; cell.Authorize(r, role) {
				return store.Principal{Tenant: cell.Tenant, Namespace: cell.Namespace, Actor: role, Pool: pool}, true
			}
		}
		return store.Principal{}, false
	})
}

func executionHandler(db store.Store, identity func(*http.Request) (store.Principal, bool)) http.Handler {
	mux := new(apiMux)
	route := func(method, path, op string, status int) {
		mux.HandleFunc(method+" /v1/namespaces/{namespace}/"+path, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			p, ok := identity(r)
			if !ok || !p.Valid() {
				reject(w, 401, "UNAUTHENTICATED")
				return
			}
			if p.Namespace != r.PathValue("namespace") {
				reject(w, 404, "HIDDEN_RESOURCE")
				return
			}
			ctx, id, key := r.Context(), r.PathValue("id"), r.Header.Get("Idempotency-Key")
			var req request
			if method == "POST" {
				b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, compiler.MaxSource+4096))
				if err != nil {
					reject(w, 422, "LIMIT_EXCEEDED")
					return
				}
				if key == "" || !registry.Decode(op, b, &req) {
					reject(w, 422, "INVALID_SCHEMA")
					return
				}
			}
			var data any
			var err error
			switch op {
			case "publishRelease":
				data, err = db.Publish(ctx, p, key, req.Graph, req.LockDigest)
			case "startExecution":
				data, err = db.Start(ctx, p, key, req.ReleaseID, req.BusinessKey, req.Input)
			case "getExecution":
				data, err = db.Get(ctx, p, id)
			case "getHistory":
				data, err = db.History(ctx, p, id)
			case "changeExecution":
				data, err = db.Action(ctx, p, key, id, req.Action, req.Reason, req.Revision)
			case "claimWorkerTask":
				data, err = db.Claim(ctx, p, key, id, req.DispatchID)
			case "renewWorkerTask":
				until, e := db.Renew(ctx, p, key, id, req.AttemptID, req.Epoch)
				data, err = store.Object{"expiresAt": until}, e
			}
			if err != nil {
				var d *compiler.Diagnostic
				switch {
				case errors.As(err, &d):
					reject(w, 422, d.Code)
				case errors.Is(err, store.ErrHidden):
					reject(w, 404, err.Error())
				case errors.Is(err, store.ErrDenied):
					reject(w, 403, err.Error())
				case (op == "claimWorkerTask" || op == "renewWorkerTask") && errors.Is(err, kernel.ErrConflict):
					// A reader fence is local to this host. Older SDKs ACK any 409.
					w.Header().Set("Retry-After", "1")
					reject(w, http.StatusServiceUnavailable, "UNAVAILABLE")
				case errors.Is(err, store.ErrStale), errors.Is(err, store.ErrReused), errors.Is(err, kernel.ErrConflict):
					reject(w, 409, err.Error())
				case errors.Is(err, kernel.ErrInput), errors.Is(err, store.ErrLimit):
					reject(w, 422, err.Error())
				default:
					reject(w, 503, "UNAVAILABLE")
				}
				return
			}
			w.WriteHeader(status)
			json.NewEncoder(w).Encode(data)
		})
	}
	route("POST", "releases", "publishRelease", 201)
	route("POST", "executions", "startExecution", 202)
	route("GET", "executions/{id}", "getExecution", 200)
	route("GET", "executions/{id}/events", "getHistory", 200)
	route("POST", "executions/{id}/actions", "changeExecution", 202)
	route("POST", "tasks/{id}/claim", "claimWorkerTask", 200)
	route("POST", "tasks/{id}/renew", "renewWorkerTask", 200)
	return mux
}

func reject(w http.ResponseWriter, status int, code string) {
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(store.Object{"correlationId": rand.Text(), "code": code, "message": http.StatusText(status)})
}
