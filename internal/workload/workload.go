// Package workload defines the isolated synthetic staging cell. Its trust
// domain, endpoints and scope are deployment constants, never request fields.
package workload

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/nats-io/nats.go"
)

const (
	Tenant    = "acme"
	Namespace = "staging"
	Prefix    = "spiffe://tessora.internal/acme/staging/"
	API       = "https://api.tessora.svc:8443"
	Broker    = "tls://nats.data.svc:4222"
)

var ErrIdentity = errors.New("invalid workload identity")

func Trusted(cert *x509.Certificate, role string, now time.Time) bool {
	return cert != nil && len(cert.URIs) == 1 && cert.URIs[0].String() == Prefix+role &&
		cert.NotAfter.Sub(cert.NotBefore) <= 24*time.Hour && !now.Before(cert.NotBefore) && now.Before(cert.NotAfter)
}

func Identity(role string) (*tls.Config, error) {
	pair, err := tls.LoadX509KeyPair("/identity/tls.crt", "/identity/tls.key")
	if err != nil {
		return nil, ErrIdentity
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil || !Trusted(leaf, role, time.Now()) {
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

func Connect(config *tls.Config) (*nats.Conn, error) {
	role := strings.TrimPrefix(config.Certificates[0].Leaf.URIs[0].String(), Prefix)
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

func Authorize(r *http.Request, role string) bool {
	return r.TLS != nil && len(r.TLS.VerifiedChains) > 0 && len(r.TLS.PeerCertificates) > 0 && Trusted(r.TLS.PeerCertificates[0], role, time.Now())
}

func Metrics(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/metrics" || !Authorize(r, "metrics") {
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
