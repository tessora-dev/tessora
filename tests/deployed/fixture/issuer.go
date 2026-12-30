package main

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/subtle"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/go-jose/go-jose/v4"
	"golang.org/x/oauth2"
)

// issuer is a stand-in for the organization's identity provider. It signs
// in whoever the login hint names, which only a test fixture may do. It
// still enforces what a real one enforces on the control plane: the exact
// client, redirect, secret, one-time code and PKCE verifier.
func issuer() {
	self, client, redirect := os.Getenv("ISSUER_URL"), os.Getenv("ISSUER_CLIENT_ID"), os.Getenv("ISSUER_REDIRECT_URL")
	secret, err := os.ReadFile("/oidc/client-secret")
	must(err, "client secret")
	private, err := rsa.GenerateKey(rand.Reader, 2048)
	must(err, "signing key")
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: private}, nil)
	must(err, "signer")
	type grant struct{ subject, nonce, challenge string }
	var mu sync.Mutex
	codes := map[string]grant{}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"issuer": self, "authorization_endpoint": self + "/authorize", "token_endpoint": self + "/token", "jwks_uri": self + "/keys", "id_token_signing_alg_values_supported": []string{"RS256"}})
	})
	mux.HandleFunc("GET /keys", func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &private.PublicKey, Use: "sig", Algorithm: "RS256"}}})
	})
	mux.HandleFunc("GET /authorize", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("client_id") != client || q.Get("redirect_uri") != redirect || q.Get("response_type") != "code" || q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" || q.Get("nonce") == "" || q.Get("state") == "" || q.Get("login_hint") == "" {
			w.WriteHeader(400)
			return
		}
		code := rand.Text()
		mu.Lock()
		codes[code] = grant{q.Get("login_hint"), q.Get("nonce"), q.Get("code_challenge")}
		mu.Unlock()
		http.Redirect(w, r, redirect+"?"+url.Values{"state": {q.Get("state")}, "code": {code}}.Encode(), http.StatusFound)
	})
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		id, pass, basic := r.BasicAuth()
		if !basic {
			id, pass = r.FormValue("client_id"), r.FormValue("client_secret")
		}
		mu.Lock()
		g, ok := codes[r.FormValue("code")]
		delete(codes, r.FormValue("code"))
		mu.Unlock()
		if !ok || id != client || subtle.ConstantTimeCompare([]byte(pass), []byte(strings.TrimSpace(string(secret)))) != 1 || r.FormValue("redirect_uri") != redirect || oauth2.S256ChallengeFromVerifier(r.FormValue("code_verifier")) != g.challenge {
			w.WriteHeader(400)
			return
		}
		now := time.Now()
		raw, _ := json.Marshal(map[string]any{"iss": self, "sub": g.subject, "aud": client, "nonce": g.nonce, "iat": now.Unix(), "exp": now.Add(10 * time.Minute).Unix()})
		signed, err := signer.Sign(raw)
		if err != nil {
			w.WriteHeader(500)
			return
		}
		jwt, err := signed.CompactSerialize()
		if err != nil {
			w.WriteHeader(500)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"access_token": rand.Text(), "token_type": "Bearer", "id_token": jwt})
	})
	must((&http.Server{Addr: ":8443", Handler: mux, ReadHeaderTimeout: 5 * time.Second}).ListenAndServeTLS("/identity/tls.crt", "/identity/tls.key"), "issuer")
}
