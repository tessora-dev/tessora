package transport

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"example.com/tessora/internal/store"
)

type OIDCConfig struct {
	Issuer, ClientID, ClientSecret, RedirectURL string
	Client                                      *http.Client
}

func secureURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.Fragment == ""
}

// Login uses provider discovery only for a configured issuer. The callback
// is fixed at deployment and never derived from a request Host header.
func Login(ctx context.Context, db store.Store, scope store.Principal, c OIDCConfig) (http.Handler, error) {
	if !secureURL(c.Issuer) || !secureURL(c.RedirectURL) || c.ClientID == "" || !scope.Valid() || scope.Pool != "" {
		return nil, errors.New("invalid OIDC configuration")
	}
	if c.Client == nil {
		c.Client = &http.Client{Timeout: 10 * time.Second}
	}
	provider, err := oidc.NewProvider(oidc.ClientContext(ctx, c.Client), c.Issuer)
	if err != nil {
		return nil, err
	}
	endpoint := provider.Endpoint()
	var metadata struct {
		Keys string `json:"jwks_uri"`
	}
	if provider.Claims(&metadata) != nil || !secureURL(metadata.Keys) || !secureURL(endpoint.AuthURL) || !secureURL(endpoint.TokenURL) {
		return nil, errors.New("invalid OIDC endpoints")
	}
	client := oauth2.Config{ClientID: c.ClientID, ClientSecret: c.ClientSecret, RedirectURL: c.RedirectURL, Endpoint: endpoint, Scopes: []string{oidc.ScopeOpenID}}
	verifier := provider.Verifier(&oidc.Config{ClientID: c.ClientID})
	mux := http.NewServeMux()
	mux.HandleFunc("GET /auth/login", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		state, browser := rand.Text(), rand.Text()
		l := store.Login{Nonce: rand.Text(), Verifier: oauth2.GenerateVerifier()}
		if err := db.BeginLogin(r.Context(), scope, state+"."+browser, l); err != nil {
			reject(w, 503, "UNAVAILABLE")
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "__Host-tessora-login", Value: browser, Secure: true, HttpOnly: true, Path: "/", SameSite: http.SameSiteLaxMode, MaxAge: 300})
		http.Redirect(w, r, client.AuthCodeURL(state, oauth2.S256ChallengeOption(l.Verifier), oidc.Nonce(l.Nonce)), http.StatusFound)
	})
	mux.HandleFunc("GET /auth/callback", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Type", "application/json")
		deny := func() { reject(w, 401, "UNAUTHENTICATED") }
		cookie, err := r.Cookie("__Host-tessora-login")
		q := r.URL.Query()
		if err != nil || len(q["state"]) != 1 || len(q["code"]) != 1 || q.Get("code") == "" || q.Has("error") {
			deny()
			return
		}
		ctx := oidc.ClientContext(r.Context(), c.Client)
		l, err := db.ConsumeLogin(ctx, scope, q.Get("state")+"."+cookie.Value)
		if err != nil {
			deny()
			return
		}
		token, err := client.Exchange(ctx, q.Get("code"), oauth2.VerifierOption(l.Verifier))
		if err != nil {
			deny()
			return
		}
		raw, _ := token.Extra("id_token").(string)
		id, err := verifier.Verify(ctx, raw)
		if err != nil || id.Nonce != l.Nonce || id.Issuer != c.Issuer || id.Subject == "" || len(id.Audience) != 1 {
			deny()
			return
		}
		var claims struct {
			AuthorizedParty string `json:"azp"`
		}
		if id.Claims(&claims) != nil || claims.AuthorizedParty != "" && claims.AuthorizedParty != c.ClientID {
			deny()
			return
		}
		s, err := db.NewSession(ctx, scope, id.Issuer, id.Subject, id.Expiry)
		if err != nil {
			deny()
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "__Host-tessora-login", Path: "/", Secure: true, HttpOnly: true, MaxAge: -1})
		http.SetCookie(w, &http.Cookie{Name: "__Host-tessora", Value: s.Token, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode, Expires: s.Expiry})
		json.NewEncoder(w).Encode(store.Object{"csrfToken": s.CSRF, "expiresAt": s.Expiry})
	})
	return mux, nil
}
