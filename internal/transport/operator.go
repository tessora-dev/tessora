package transport

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"

	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/registry"
	"example.com/tessora/internal/store"
)

// The deployed control plane offers these recovery actions. Upgrade, traffic,
// continuation and history maintenance stay with the lab server. The store
// decides who may close: one operator on the core alone, nobody alone where
// the review by two people is installed or the scope requires it.
var basicRecovery = []string{"status", "tree", "restart", "waive", "close"}

// OperatorHandler is the human surface of a deployed cell: OIDC login,
// workflow status and recovery, incident review, and the routes that the
// configured Pack declares. It mounts no route for a particular application.
// Every request needs a member session. A workload certificate is not one.
// hint is called after a change of a pool's desired Runtime state has
// committed. It may be nil: a Runtime that gets no hint learns the state at
// its next report.
func OperatorHandler(db store.Store, scope store.Principal, login http.Handler, hint func(pool string, generation int64)) http.Handler {
	mux := new(apiMux)
	if login != nil {
		mux.Handle("/auth/", login)
	}
	serve := func(method, path string, call func(r *http.Request, c store.Credentials, key string, body []byte) (any, error)) {
		mux.HandleFunc(method+" /v1/namespaces/{namespace}/"+path, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			if r.PathValue("namespace") != scope.Namespace {
				reject(w, 404, "HIDDEN_RESOURCE")
				return
			}
			var c store.Credentials
			if auth := r.Header.Get("Authorization"); auth != "" {
				c.Token, _ = strings.CutPrefix(auth, "Bearer ")
			} else if cookie, err := r.Cookie("__Host-tessora"); err == nil {
				c.Token = cookie.Value
				c.CookieWrite = method != "GET"
				c.CSRF = r.Header.Get("X-CSRF-Token")
			}
			if c.Token == "" {
				reject(w, 401, "UNAUTHENTICATED")
				return
			}
			key := r.Header.Get("Idempotency-Key")
			var body []byte
			if method == "POST" {
				var err error
				body, err = io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
				if err != nil || key == "" {
					reject(w, 422, "INVALID_SCHEMA")
					return
				}
			}
			out, err := call(r, c, key, body)
			switch err {
			case nil:
				json.NewEncoder(w).Encode(out)
			case store.ErrUnauthenticated:
				reject(w, 401, err.Error())
			case store.ErrDenied:
				reject(w, 403, err.Error())
			case store.ErrHidden:
				reject(w, 404, err.Error())
			case kernel.ErrConflict, store.ErrReused, store.ErrEvidence, store.ErrVersionReader:
				reject(w, 409, err.Error())
			case kernel.ErrInput:
				reject(w, 422, err.Error())
			default:
				reject(w, 503, "UNAVAILABLE")
			}
		})
	}
	if db.WorkflowRecovery {
		serve("POST", "registry/runs/{id}/recovery", func(r *http.Request, c store.Credentials, key string, body []byte) (any, error) {
			var cmd store.RecoveryCommand
			if !registry.Decode("recoverWorkflow", body, &cmd) {
				return nil, kernel.ErrInput
			}
			if !slices.Contains(basicRecovery, cmd.Action) {
				return nil, store.ErrHidden
			}
			return db.RecoverWorkflow(r.Context(), scope, c, r.PathValue("id"), key, cmd)
		})
		// The review by two people is an operation of a module.
		if review := db.Operations["reviewIncidents"]; review != nil && db.ReconciliationKey != "" {
			serve("POST", "registry/incidents", func(r *http.Request, c store.Credentials, key string, body []byte) (any, error) {
				return review(r.Context(), db, store.Request{Scope: scope, Credentials: c, Op: "reviewIncidents", Key: key, Body: body})
			})
		}
	}
	// Pause, drain, disable and status of worker Runtimes (ADR 005). The
	// Controller enforces the stored state on every claim, so the route works
	// on a worker that does not cooperate.
	serve("POST", "registry/runtimes", func(r *http.Request, c store.Credentials, key string, body []byte) (any, error) {
		var cmd store.RuntimeCommand
		if !registry.Decode("manageRuntimes", body, &cmd) {
			return nil, kernel.ErrInput
		}
		out, err := db.ManageRuntimes(r.Context(), scope, c, key, cmd)
		if err == nil && hint != nil && cmd.Action != "list" {
			if generation := runtimeGeneration(out); generation > 0 {
				hint(cmd.Pool, generation)
			}
		}
		return out, err
	})
	for _, declared := range db.Pack.Routes() {
		serve(declared.Method, "packs/"+db.Pack.ID()+"/"+declared.Path, func(r *http.Request, c store.Credentials, key string, body []byte) (any, error) {
			if declared.Method == "POST" && !json.Valid(body) {
				return nil, kernel.ErrInput
			}
			return db.PackRoute(r.Context(), scope, c, declared, r.PathValue("id"), key, body)
		})
	}
	return mux
}

// runtimeGeneration reads the generation from the answer to a change, which
// is the stored receipt when the request was a repeat.
func runtimeGeneration(out any) int64 {
	raw, ok := out.(json.RawMessage)
	if !ok {
		var err error
		if raw, err = json.Marshal(out); err != nil {
			return 0
		}
	}
	var answer struct{ Desired store.Desired }
	if json.Unmarshal(raw, &answer) != nil {
		return 0
	}
	return answer.Desired.Generation
}
