package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"testing"

	"example.com/tessora/internal/bpm"
	"example.com/tessora/internal/store"
	"example.com/tessora/internal/transport"
)

func TestShipmentMount(t *testing.T) {
	key := base64.StdEncoding.EncodeToString(make([]byte, ed25519.PublicKeySize))
	for _, tc := range []struct {
		pack, key   string
		fail, mount bool
	}{
		{"", key, true, false},
		{"maintenance", key, true, false},
		{"procurement", "", false, false},
		{"procurement", "!", true, false},
		{"procurement", "YQ==", true, false},
		{"procurement", key, false, true},
	} {
		p, err := configuredPack(tc.pack, "", "")
		if err != nil {
			t.Fatal(err)
		}
		reads := 0
		h, err := shipmentHandler(bpm.Install(store.Store{Pack: p}), store.Principal{Tenant: "acme", Namespace: "lab"}, tc.key, func(name string) string {
			if name != "shipment" {
				t.Fatal(name)
			}
			reads++
			return "fixture"
		})
		if (err != nil) != tc.fail || (h != nil) != tc.mount || reads != 0 && !tc.mount || tc.mount && reads != 1 {
			t.Fatalf("%+v: err=%v mounted=%v reads=%d", tc, err, h != nil, reads)
		}
		api := transport.MountAPI(http.NotFoundHandler(), nil, h)
		w := httptest.NewRecorder()
		api.ServeHTTP(w, httptest.NewRequest("POST", "/v1/namespaces/lab/signals", nil))
		if tc.mount && w.Code != 401 || !tc.mount && w.Code != 404 {
			t.Fatalf("%+v: %d", tc, w.Code)
		}
	}
}
