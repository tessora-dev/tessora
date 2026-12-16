package transport

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"golang.org/x/oauth2"
)

// The only issuer contacted is this test's TLS loopback server.
func TestOIDC(t *testing.T) {
	l := accessLab(t)
	private, err := rsa.GenerateKey(rand.Reader, 2048)
	check(t, err)
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: private}, nil)
	check(t, err)
	mux := http.NewServeMux()
	issuer := httptest.NewTLSServer(mux)
	defer issuer.Close()
	l.exec("UPDATE wf.member SET issuer=$2 WHERE ns=$1 AND actor='may'", issuer.URL)
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(obj{"issuer": issuer.URL, "authorization_endpoint": issuer.URL + "/authorize", "token_endpoint": issuer.URL + "/token", "jwks_uri": issuer.URL + "/keys", "id_token_signing_alg_values_supported": []string{"RS256"}})
	})
	mux.HandleFunc("/keys", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &private.PublicKey, Use: "sig", Algorithm: "RS256"}}})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		parts := strings.Split(r.FormValue("code"), ".")
		if len(parts) != 3 || oauth2.S256ChallengeFromVerifier(r.FormValue("code_verifier")) != parts[1] {
			t.Error("invalid PKCE proof")
			w.WriteHeader(400)
			return
		}
		claims := obj{"iss": issuer.URL, "sub": "may", "aud": "client", "nonce": parts[0], "exp": time.Now().Add(5 * time.Minute).Unix(), "iat": time.Now().Unix(), "role": "manager", "actor": "john"}
		switch parts[2] {
		case "nonce":
			claims["nonce"] = "wrong"
		case "issuer":
			claims["iss"] = "https://other.invalid"
		case "subject":
			claims["sub"] = "unknown"
		case "audience":
			claims["aud"] = "wrong"
		case "expiry":
			claims["exp"] = time.Now().Add(-time.Minute).Unix()
		}
		raw, _ := json.Marshal(claims)
		s, err := signer.Sign(raw)
		if err != nil {
			t.Error(err)
			return
		}
		jwt, err := s.CompactSerialize()
		if err != nil {
			t.Error(err)
			return
		}
		if parts[2] == "signature" {
			jwt += "bad"
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(obj{"access_token": "synthetic", "token_type": "Bearer", "id_token": jwt})
	})
	login, err := Login(t.Context(), l.db, l.scope, OIDCConfig{Issuer: issuer.URL, ClientID: "client", RedirectURL: "https://app.invalid/auth/callback", Client: issuer.Client()})
	check(t, err)
	for _, mode := range []string{"state", "nonce", "issuer", "subject", "audience", "expiry", "signature", "ok"} {
		w := httptest.NewRecorder()
		login.ServeHTTP(w, httptest.NewRequest("GET", "/auth/login", nil))
		if w.Code != 302 {
			t.Fatal(w.Code)
		}
		u, err := url.Parse(w.Header().Get("Location"))
		check(t, err)
		q := u.Query()
		if q.Get("code_challenge_method") != "S256" || q.Get("nonce") == "" {
			t.Fatal("missing PKCE or nonce")
		}
		state := q.Get("state")
		if mode == "state" {
			state = "wrong"
		}
		callback := "/auth/callback?state=" + state + "&code=" + q.Get("nonce") + "." + q.Get("code_challenge") + "." + mode
		req := httptest.NewRequest("GET", callback, nil)
		req.AddCookie(w.Result().Cookies()[0])
		w = httptest.NewRecorder()
		login.ServeHTTP(w, req)
		if mode != "ok" {
			if w.Code != 401 {
				t.Fatal(mode, w.Code)
			}
			continue
		}
		if w.Code != 200 {
			t.Fatal(mode, w.Code)
		}
		replay := httptest.NewRecorder()
		login.ServeHTTP(replay, req)
		if replay.Code != 401 {
			t.Fatal("replayed callback")
		}
		cookie := w.Result().Cookies()[1]
		if !cookie.HttpOnly || !cookie.Secure || cookie.SameSite != http.SameSiteStrictMode {
			t.Fatal("insecure cookie")
		}
		var result obj
		check(t, json.Unmarshal(w.Body.Bytes(), &result))
		path := "/v1/namespaces/" + l.scope.Namespace + "/" + l.task("buyer") + "/claim"
		for _, want := range []int{403, 200} {
			r := httptest.NewRequest("POST", path, strings.NewReader(`{"revision":1}`))
			r.AddCookie(cookie)
			r.Header.Set("Idempotency-Key", rand.Text())
			if want == 200 {
				r.Header.Set("X-CSRF-Token", result["csrfToken"].(string))
			}
			w = httptest.NewRecorder()
			l.api.ServeHTTP(w, r)
			if w.Code != want {
				t.Fatal(w.Code)
			}
		}
		l.count("human_task WHERE ns=$1 AND assignee='may'", 1)
	}
}
