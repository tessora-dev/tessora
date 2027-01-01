package transport

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/registry"
	"example.com/tessora/internal/store"
	"example.com/tessora/internal/workload"
)

// Replies adds the entry by which an outside system answers a wait that a
// flow declared with `reply` (ADR 008, section 8). Each session belongs to
// one outside system and carries its role. These sessions reach this entry
// and nothing else: they are not the sessions of the execution API. Whether
// a role may answer a given wait is decided by the flow, in the store.
func Replies(db store.Store, sessions map[string]store.Principal, core http.Handler) http.Handler {
	if len(sessions) == 0 {
		return core
	}
	return replies(db, core, func(r *http.Request) (store.Principal, bool) {
		token, bearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		p, ok := sessions[token]
		return p, ok && bearer && token != ""
	})
}

// CellReplies is the same entry in a deployed cell. An outside system proves
// its identity with a certificate of the cell whose role is reply- followed
// by one of the roles that the deployment lists. No other certificate of the
// cell, and no member's session, reaches the entry.
func CellReplies(db store.Store, cell workload.Cell, roles []string, core http.Handler) http.Handler {
	if len(roles) == 0 {
		return core
	}
	return replies(db, core, func(r *http.Request) (store.Principal, bool) {
		for _, role := range roles {
			if cell.Authorize(r, "reply-"+role) {
				return store.Principal{Tenant: cell.Tenant, Namespace: cell.Namespace, Actor: "reply-" + role, Role: role}, true
			}
		}
		return store.Principal{}, false
	})
}

func replies(db store.Store, core http.Handler, identity func(*http.Request) (store.Principal, bool)) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/", core)
	mux.HandleFunc("POST /v1/namespaces/{namespace}/executions/{id}/replies", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		p, ok := identity(r)
		if !ok || !p.Valid() || p.Role == "" {
			reject(w, 401, "UNAUTHENTICATED")
			return
		}
		if p.Namespace != r.PathValue("namespace") {
			reject(w, 404, "HIDDEN_RESOURCE")
			return
		}
		var f store.WaitReply
		b, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
		if e != nil || !registry.Decode("replyWait", b, &f) {
			reject(w, 422, "INVALID_SCHEMA")
			return
		}
		run, e := db.ReplyWait(r.Context(), p, r.Header.Get("Idempotency-Key"), r.PathValue("id"), f)
		switch {
		case e == nil:
			w.WriteHeader(202)
			json.NewEncoder(w).Encode(run)
		case errors.Is(e, store.ErrHidden):
			reject(w, 404, "HIDDEN_RESOURCE")
		case errors.Is(e, store.ErrDenied):
			reject(w, 403, e.Error())
		case errors.Is(e, store.ErrStale), errors.Is(e, store.ErrReused), errors.Is(e, kernel.ErrConflict):
			reject(w, 409, e.Error())
		case errors.Is(e, kernel.ErrInput), errors.Is(e, store.ErrLimit):
			reject(w, 422, e.Error())
		default:
			reject(w, 503, "UNAVAILABLE")
		}
	})
	return mux
}
