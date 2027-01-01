package transport

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"example.com/tessora/examples/packs"
	"example.com/tessora/examples/shipment"
	"example.com/tessora/internal/bpm"
	"example.com/tessora/internal/store"
)

func TestSignalAdapterSelection(t *testing.T) {
	for _, name := range []string{"", "maintenance", "procurement"} {
		p, err := packs.Load(name)
		check(t, err)
		db := bpm.Install(store.Store{Pack: p})
		for _, source := range []string{"", "other", "shipment"} {
			if h := SignalHandler(db, store.Principal{}, "", nil, source, nil); h != nil {
				t.Fatal("mounted missing adapter")
			}
			h := SignalHandler(db, store.Principal{}, "", nil, source, shipment.Handler)
			if (h != nil) != (name == "procurement" && source == "shipment") {
				t.Fatalf("pack %q source %q mounted=%v", name, source, h != nil)
			}
		}
	}
}

func TestSignalRejections(t *testing.T) {
	p, err := packs.Load("procurement")
	check(t, err)
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	check(t, err)
	scope := store.Principal{Tenant: "acme", Namespace: "lab"}
	h := SignalHandler(bpm.Install(store.Store{Pack: p}), scope, "fixture", pub, "shipment", shipment.Handler)
	api := MountAPI(http.NotFoundHandler(), nil, h)
	for _, tc := range []struct {
		token, namespace, signedTenant, body string
		status                               int
		code                                 string
	}{
		{"wrong", "lab", "acme", "{}", 401, "UNAUTHENTICATED"},
		{"fixture", "other", "acme", "{}", 404, "HIDDEN_RESOURCE"},
		{"fixture", "lab", "other", "{}", 403, "ACCESS_DENIED"},
		{"fixture", "lab", "acme", strings.Repeat(" ", 64<<10), 422, "INVALID_SCHEMA"},
		{"fixture", "lab", "acme", strings.Repeat(" ", (64<<10)+1), 422, "LIMIT_EXCEEDED"},
	} {
		r := httptest.NewRequest("POST", "/v1/namespaces/"+tc.namespace+"/signals", strings.NewReader(tc.body))
		r.Header.Set("Authorization", "Bearer "+tc.token)
		sig := ed25519.Sign(priv, []byte(tc.signedTenant+"\n"+tc.namespace+"\n"+tc.body))
		r.Header.Set("Signal-Signature", base64.StdEncoding.EncodeToString(sig))
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		var got map[string]string
		check(t, json.Unmarshal(w.Body.Bytes(), &got))
		if w.Code != tc.status || w.Header().Get("Content-Type") != "application/json" || len(got) != 3 || got["code"] != tc.code || got["correlationId"] == "" || got["message"] != http.StatusText(tc.status) {
			t.Errorf("want %d %s, got %d %v", tc.status, tc.code, w.Code, got)
		}
	}
}
