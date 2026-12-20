package transport

import (
	"crypto/ed25519"
	"net/http"

	"example.com/tessora/examples/shipment"
	"example.com/tessora/internal/store"
)

// ShipmentHandler preserves the legacy fixture mount and error envelope.
func ShipmentHandler(db store.Store, scope store.Principal, token string, pub ed25519.PublicKey) http.Handler {
	return shipment.Handler(db, scope, token, pub, reject)
}
