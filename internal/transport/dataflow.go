package transport

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/store"
)

// FlowObjects is separate from the frozen legacy API. Reuse the same
// server-issued principals and keep credentials out of task envelopes.
func FlowObjects(db store.Store, sessions map[string]store.Principal, core http.Handler) http.Handler {
	mux := http.NewServeMux()
	handle := func(w http.ResponseWriter, r *http.Request) {
		token, bearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		p, ok := sessions[token]
		w.Header().Set("Cache-Control", "no-store")
		if !ok || !bearer || token == "" || !p.Valid() {
			reject(w, 401, "UNAUTHENTICATED")
			return
		}
		if p.Namespace != r.PathValue("namespace") {
			reject(w, 404, "HIDDEN_RESOURCE")
			return
		}
		var err error
		if r.Method == "POST" {
			if p.Pool != "" {
				reject(w, 403, "FORBIDDEN")
				return
			}
			body, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
			if e != nil {
				reject(w, 413, "LIMIT_EXCEEDED")
				return
			}
			var meta store.Object
			meta, err = db.PutFlowObject(r.Context(), p, r.Header.Get("Idempotency-Key"), r.Header.Get("Content-Type"), body)
			if err == nil {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(201)
				json.NewEncoder(w).Encode(meta)
				return
			}
		} else {
			epoch, _ := strconv.Atoi(r.Header.Get("Tessora-Epoch"))
			var body []byte
			body, err = db.ReadFlowObject(r.Context(), p, r.PathValue("id"), r.Header.Get("Tessora-Attempt"), epoch, r.PathValue("port"))
			if err == nil {
				w.Header().Set("Content-Type", "application/octet-stream")
				w.Header().Set("X-Content-Type-Options", "nosniff")
				w.Write(body)
				return
			}
		}
		switch {
		case errors.Is(err, kernel.ErrInput):
			reject(w, 422, "INVALID_SCHEMA")
		case errors.Is(err, store.ErrDenied), errors.Is(err, store.ErrHidden):
			reject(w, 404, "HIDDEN_RESOURCE")
		case errors.Is(err, store.ErrStale), errors.Is(err, store.ErrReused):
			reject(w, 409, err.Error())
		default:
			reject(w, 503, "UNAVAILABLE")
		}
	}
	mux.HandleFunc("POST /v1/namespaces/{namespace}/flow-objects", handle)
	mux.HandleFunc("GET /v1/namespaces/{namespace}/tasks/{id}/inputs/{port}", handle)
	mux.Handle("/", core)
	return mux
}
