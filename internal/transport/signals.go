package transport

import (
	"crypto/ed25519"
	"net/http"

	"example.com/tessora/internal/store"
)

// SignalAdapter binds a host-selected source to the transport error envelope.
type SignalAdapter func(store.Store, store.Principal, string, ed25519.PublicKey, func(http.ResponseWriter, int, string)) http.Handler

// SignalHandler leaves the optional route unmounted without a matching source.
func SignalHandler(db store.Store, scope store.Principal, token string, pub ed25519.PublicKey, source string, adapter SignalAdapter) http.Handler {
	if adapter == nil || source == "" || db.Pack.SignalSource() != source {
		return nil
	}
	return adapter(db, scope, token, pub, reject)
}
