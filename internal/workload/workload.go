// Package workload defines one isolated deployed cell. Its trust domain and
// endpoints are constants. Its tenant and namespace are deployment
// configuration, read once at startup and never taken from a request.
package workload

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/nats-io/nats.go"
)

const (
	API    = "https://api.tessora.svc:8443"
	Broker = "tls://nats.data.svc:4222"
)

var ErrIdentity = errors.New("invalid workload identity")

// Cell is the single tenant and namespace that one deployment serves.
type Cell struct{ Tenant, Namespace string }

// A scope name is one SPIFFE path segment and one NATS subject token.
var scopeName = regexp.MustCompile("^[a-z][a-z0-9_]{0,30}$")

// A role is one path segment and one subject token: a control role, or
// worker- followed by a pool.
var roleName = regexp.MustCompile("^[a-z][a-z0-9_-]{0,95}$")

func (c Cell) Valid() bool {
	return scopeName.MatchString(c.Tenant) && scopeName.MatchString(c.Namespace)
}

// FromEnv reads the deployment's scope. There is no default cell.
func FromEnv() (Cell, error) {
	c := Cell{os.Getenv("TESSORA_TENANT"), os.Getenv("TESSORA_NAMESPACE")}
	if !c.Valid() {
		return Cell{}, ErrIdentity
	}
	return c, nil
}

// Prefix is empty for an invalid cell, so no certificate can match it.
func (c Cell) Prefix() string {
	if !c.Valid() {
		return ""
	}
	return "spiffe://tessora.internal/" + c.Tenant + "/" + c.Namespace + "/"
}

func (c Cell) Trusted(cert *x509.Certificate, role string, now time.Time) bool {
	return c.Valid() && roleName.MatchString(role) && cert != nil && len(cert.URIs) == 1 && cert.URIs[0].String() == c.Prefix()+role &&
		cert.NotAfter.Sub(cert.NotBefore) <= 24*time.Hour && !now.Before(cert.NotBefore) && now.Before(cert.NotAfter)
}

func (c Cell) Identity(role string) (*tls.Config, error) {
	pair, err := tls.LoadX509KeyPair("/identity/tls.crt", "/identity/tls.key")
	if err != nil {
		return nil, ErrIdentity
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil || !c.Trusted(leaf, role, time.Now()) {
		return nil, ErrIdentity
	}
	pair.Leaf = leaf
	roots := x509.NewCertPool()
	pem, err := os.ReadFile("/identity/ca.crt")
	if err != nil || !roots.AppendCertsFromPEM(pem) {
		return nil, ErrIdentity
	}
	return &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: roots, ClientCAs: roots, ClientAuth: tls.RequireAndVerifyClientCert, Certificates: []tls.Certificate{pair}}, nil
}

// Connect names the private inbox after the verified role, the last path
// segment of the workload's own identity.
func Connect(config *tls.Config) (*nats.Conn, error) {
	leaf := config.Certificates[0].Leaf
	if leaf == nil || len(leaf.URIs) != 1 {
		return nil, ErrIdentity
	}
	role := leaf.URIs[0].Path[strings.LastIndexByte(leaf.URIs[0].Path, '/')+1:]
	if !roleName.MatchString(role) {
		return nil, ErrIdentity
	}
	peers, err := DataPeers(os.Getenv("TESSORA_NATS_PEERS"), "nats", 3)
	if err != nil {
		return nil, err
	}
	seeds := Broker
	cfg := config.Clone()
	if len(peers) > 1 {
		for i, peer := range peers {
			peers[i] = "tls://" + peer + ":4222"
		}
		seeds = strings.Join(peers, ",")
		cfg.ServerName = "nats.data.svc"
	}
	return ConnectBroker(seeds, nats.CustomInboxPrefix("_INBOX."+role), nats.Secure(cfg), nats.RetryOnFailedConnect(true))
}

// Probes are private to the pod. An expired identity disables readiness
// even when an existing TLS connection is still alive.
func Probes(ctx context.Context, config *tls.Config, ready func(context.Context) bool) error {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /live", func(http.ResponseWriter, *http.Request) {})
	mux.HandleFunc("GET /ready", func(w http.ResponseWriter, r *http.Request) {
		c, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if ctx.Err() != nil || !time.Now().Before(config.Certificates[0].Leaf.NotAfter) || !ready(c) {
			w.WriteHeader(503)
		}
	})
	return (&http.Server{Addr: "127.0.0.1:9090", Handler: mux, ReadHeaderTimeout: 2 * time.Second}).ListenAndServe()
}

func Probe(path string) bool {
	if path != "ready" && path != "live" {
		return false
	}
	r, err := (&http.Client{Transport: &http.Transport{}, Timeout: 3 * time.Second}).Get("http://127.0.0.1:9090/" + path)
	if err != nil {
		return false
	}
	defer r.Body.Close()
	return r.StatusCode == 200
}

// Serve verifies client chains on every handshake and checks the selected
// workload on each request, including reused connections.
func Serve(ctx context.Context, cfg *tls.Config, addr string, handler http.Handler) error {
	s := http.Server{TLSConfig: cfg.Clone(), Addr: addr, Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: time.Minute}
	done := make(chan struct{})
	go func() {
		defer close(done)
		<-ctx.Done()
		c, cancel := context.WithTimeout(context.Background(), 35*time.Second)
		defer cancel()
		_ = s.Shutdown(c)
	}()
	err := s.ListenAndServeTLS("", "")
	if errors.Is(err, http.ErrServerClosed) {
		<-done
		return nil
	}
	return err
}

func (c Cell) Authorize(r *http.Request, role string) bool {
	return r.TLS != nil && len(r.TLS.VerifiedChains) > 0 && len(r.TLS.PeerCertificates) > 0 && c.Trusted(r.TLS.PeerCertificates[0], role, time.Now())
}

func (c Cell) Metrics(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/metrics" || !c.Authorize(r, "metrics") {
			w.WriteHeader(403)
			return
		}
		h.ServeHTTP(w, r)
	})
}

// ConnectBroker accepts the deployment's ordered seed list. Never queue
// publishes during a disconnect. Retry ownership stays with the outbox.
// nats.go maps zero back to its default buffer. Only -1 disables it.
func ConnectBroker(seeds string, opts ...nats.Option) (*nats.Conn, error) {
	return nats.Connect(seeds, append(opts, nats.MaxReconnects(-1), nats.ReconnectBufSize(-1), nats.ReconnectWait(time.Second), nats.PingInterval(5*time.Second), nats.MaxPingsOutstanding(2))...)
}

// DataPeers parses optional deployment seeds within the staging cell.
// These alter routing only. mTLS still verifies the original service name.
func DataPeers(value, service string, count int) ([]string, error) {
	if value == "" {
		return []string{service + ".data.svc"}, nil
	}
	peers := strings.Split(value, ",")
	if len(peers) != count {
		return nil, ErrIdentity
	}
	seen := make(map[string]bool)
	for _, peer := range peers {
		label, ok := strings.CutSuffix(peer, ".data.svc")
		if !ok || !strings.HasPrefix(label, service+"-") || len(label) > 63 || strings.HasSuffix(label, "-") || seen[peer] {
			return nil, ErrIdentity
		}
		for _, r := range label {
			if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
				return nil, ErrIdentity
			}
		}
		seen[peer] = true
	}
	return peers, nil
}
