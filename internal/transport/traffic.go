package transport

import (
	"encoding/json"
	"errors"
	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/registry"
	"example.com/tessora/internal/store"
	"io"
	"net/http"
	"strings"
)

// Traffic is the opt-in routing extension. Explicit startExecution requests
// and signed trigger definitions always retain their original release pins.
func Traffic(db store.Store, sessions map[string]store.Principal, core http.Handler) http.Handler {
	if !db.WorkflowRecovery {
		return core
	}
	mux := http.NewServeMux()
	mux.Handle("/", core)
	mux.HandleFunc("POST /v1/namespaces/{namespace}/traffic/{job}/executions", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		token, bearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		p, ok := sessions[token]
		if !ok || !bearer || token == "" || !p.Valid() {
			reject(w, 401, "UNAUTHENTICATED")
			return
		}
		if p.Namespace != r.PathValue("namespace") {
			reject(w, 404, "HIDDEN_RESOURCE")
			return
		}
		var req request
		b, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 70<<10))
		if e != nil || !registry.Decode("startRouted", b, &req) {
			reject(w, 422, "INVALID_SCHEMA")
			return
		}
		run, e := db.StartRouted(r.Context(), p, r.Header.Get("Idempotency-Key"), r.PathValue("job"), req.BusinessKey, req.Input)
		switch {
		case e == nil:
			w.WriteHeader(202)
			json.NewEncoder(w).Encode(run)
		case errors.Is(e, store.ErrHidden):
			reject(w, 404, "HIDDEN_RESOURCE")
		case errors.Is(e, store.ErrDenied):
			reject(w, 403, "FORBIDDEN")
		case errors.Is(e, store.ErrReused), errors.Is(e, kernel.ErrConflict):
			reject(w, 409, e.Error())
		case errors.Is(e, kernel.ErrInput), errors.Is(e, store.ErrLimit):
			reject(w, 422, "INVALID_SCHEMA")
		default:
			reject(w, 503, "UNAVAILABLE")
		}
	})
	return mux
}
