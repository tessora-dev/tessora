// Package shipment is a signed signal source for the procurement example.
package shipment

import (
	"crypto/ed25519"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"

	"example.com/tessora/internal/registry"
	"example.com/tessora/internal/store"
)

// Handler binds a single trusted source to its deployment scope.
// The signature covers scope and exact bytes, including the event ID.
func Handler(db store.Store, scope store.Principal, token string, pub ed25519.PublicKey, reject func(http.ResponseWriter, int, string)) http.Handler {
	scope.Actor, scope.Role = "shipment", "signal"
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if token == "" || subtle.ConstantTimeCompare([]byte("Bearer "+token), []byte(r.Header.Get("Authorization"))) != 1 {
			reject(w, 401, "UNAUTHENTICATED")
			return
		}
		if r.PathValue("namespace") != scope.Namespace {
			reject(w, 404, "HIDDEN_RESOURCE")
			return
		}
		b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
		if err != nil {
			reject(w, 422, "LIMIT_EXCEEDED")
			return
		}
		sig, err := base64.StdEncoding.DecodeString(r.Header.Get("Signal-Signature"))
		data := append([]byte(scope.Tenant+"\n"+scope.Namespace+"\n"), b...)
		if err != nil || len(pub) != ed25519.PublicKeySize || !ed25519.Verify(pub, data, sig) {
			reject(w, 403, "ACCESS_DENIED")
			return
		}
		var f store.Signal
		if !registry.Decode("receiveSignal", b, &f) || r.Header.Get("Idempotency-Key") != f.EventID {
			reject(w, 422, "INVALID_SCHEMA")
			return
		}
		out, err := db.Signal(r.Context(), scope, f)
		if err == store.ErrReused {
			reject(w, 409, err.Error())
			return
		}
		if err != nil {
			reject(w, 503, "UNAVAILABLE")
			return
		}
		w.WriteHeader(202)
		json.NewEncoder(w).Encode(out)
	})
}
