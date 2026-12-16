package transport

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/registry"
	"example.com/tessora/internal/store"
)

// AccessHandler binds a trusted deployment scope, independent of the lab
// control API. Neither a lab bearer nor a worker session is a human login.
func AccessHandler(db store.Store, scope store.Principal, login http.Handler) http.Handler {
	mux := http.NewServeMux()
	if login != nil {
		mux.Handle("/auth/", login)
	}
	route := func(method, path, op string) {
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
				c.CookieWrite = method == "POST"
				c.CSRF = r.Header.Get("X-CSRF-Token")
			}
			if c.Token == "" {
				reject(w, 401, "UNAUTHENTICATED")
				return
			}
			key := r.Header.Get("Idempotency-Key")
			var cmd store.HumanCommand
			if method == "POST" {
				b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
				if err != nil || key == "" || !registry.Decode(op, b, &cmd) {
					reject(w, 422, "INVALID_SCHEMA")
					return
				}
			}
			var out any
			var err error
			id := r.PathValue("id")
			switch op {
			case "getBid", "getArtifactHandle", "resolveHandle":
				out, err = db.Vendor(r.Context(), scope, c, op, r.PathValue("rfq"), id)
			default:
				out, err = db.Human(r.Context(), scope, c, op, id, key, r.Header.Get("NewChat-Session"), cmd)
			}
			if err != nil {
				switch err {
				case store.ErrUnauthenticated:
					reject(w, 401, err.Error())
				case store.ErrDenied:
					reject(w, 403, err.Error())
				case store.ErrHidden:
					reject(w, 404, err.Error())
				case kernel.ErrConflict, store.ErrReused:
					reject(w, 409, err.Error())
				case kernel.ErrInput:
					reject(w, 422, err.Error())
				default:
					reject(w, 503, "UNAVAILABLE")
				}
				return
			}
			if op == "openActionSession" {
				w.WriteHeader(201)
			}
			json.NewEncoder(w).Encode(out)
		})
	}
	route("GET", "human-tasks", "listHumanTasks")
	route("GET", "human-tasks/{id}", "getHumanTask")
	route("POST", "human-tasks/{id}/claim", "claimHumanTask")
	route("POST", "human-tasks/{id}/decisions", "decide")
	route("POST", "human-tasks/{id}/action-sessions", "openActionSession")
	route("GET", "rfqs/{rfq}/bids/{id}", "getBid")
	route("GET", "artifacts/{id}", "getArtifactHandle")
	route("GET", "read-handles/{id}", "resolveHandle")
	return mux
}
