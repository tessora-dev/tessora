// Test-only managed host. Run via run.py on a disposable database.
package main

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"runtime"
	"time"

	"example.com/tessora/examples/packs"
	"example.com/tessora/internal/bpm"
	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/store"
	"example.com/tessora/internal/transport"
	"github.com/jackc/pgx/v5/pgxpool"
)

func main() {
	if os.Getenv("TESSORA_MANAGED_DRILL") != "ephemeral" {
		log.Fatal("run tests/managed/run.py")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	pool, e := pgxpool.New(ctx, os.Getenv("TEST_DSN"))
	if e != nil || pool.Ping(ctx) != nil {
		log.Fatal("database unavailable")
	}
	defer pool.Close()
	catalog, e := packs.Catalog()
	if e != nil {
		log.Fatal("catalog unavailable")
	}
	pack, e := catalog.Load(os.Getenv("TEST_EDITION"))
	if e != nil || pack.ID() != "maintenance" {
		log.Fatal("unsupported pack")
	}
	p := store.Principal{Tenant: "acme", Namespace: "lab", Actor: "host-" + runtime.GOOS}
	db := bpm.Install(store.Store{Pool: pool, ID: rand.Text, Pack: pack, PackCatalog: catalog, WorkflowVersions: true})
	if len(os.Args) == 3 && os.Args[1] == "probe-stale" {
		// Separate test process with the stale host's exact executable and
		// configuration. There is no privileged test endpoint on the server.
		_, startErr := db.Start(ctx, p, rand.Text(), os.Args[2], rand.Text(), store.Object{"defect": false})
		tickErr := db.Tick(ctx, p)
		if !errors.Is(startErr, kernel.ErrConflict) || !errors.Is(tickErr, kernel.ErrConflict) {
			log.Fatal("stale Start or Tick was not fenced")
		}
		return
	}
	ca, e := os.ReadFile("issuer.pem")
	roots := x509.NewCertPool()
	if e != nil || !roots.AppendCertsFromPEM(ca) {
		log.Fatal("missing issuer cert")
	}
	tr := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots}}
	// Both hosts verify the same issuer name and certificate. Only the private
	// transport address differs inside the Linux test network.
	tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if addr != os.Getenv("TEST_ISSUER_ADDR") {
			return nil, fmt.Errorf("unexpected provider")
		}
		if runtime.GOOS == "linux" {
			addr = "dex:5556"
		}
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}
	client := &http.Client{Transport: tr, Timeout: 8 * time.Second}
	login, e := transport.Login(context.Background(), db, p, transport.OIDCConfig{
		Issuer: "https://" + os.Getenv("TEST_ISSUER_ADDR"), ClientID: "studio", ClientSecret: os.Getenv("TEST_CLIENT"),
		RedirectURL: os.Getenv("TEST_CALLBACK"), Client: client})
	if e != nil {
		log.Fatal("discovery failed")
	}
	pair, e := tls.LoadX509KeyPair("studio.pem", "studio.key")
	if e != nil {
		log.Fatal("missing host certificate")
	}
	address := "127.0.0.1:" + os.Getenv("TEST_PORT")
	if runtime.GOOS == "linux" {
		address = ":8443"
	}
	listener, e := net.Listen("tcp", address)
	if e != nil {
		log.Fatal("bind failed")
	}
	defer listener.Close()
	if db.AdoptPack(ctx, p) != nil {
		log.Fatal("adoption refused")
	}
	// Run the same immutable workflow at each startup.
	rel := os.Getenv("TEST_RELEASE")
	if rel == "" {
		raw, err := os.ReadFile("inspection.yaml")
		if err != nil {
			log.Fatal("fixture missing")
		}
		plan, err := pack.Compile(raw)
		if err != nil {
			log.Fatal("fixture invalid")
		}
		published, err := db.Publish(ctx, p, rand.Text(), raw, plan.LockDigest())
		if err != nil {
			log.Fatal("fixture publish failed")
		}
		rel = published.ID
	}
	result, err := db.Start(ctx, p, rand.Text(), rel, rand.Text(), store.Object{"defect": false})
	if err != nil || result.Status != "COMPLETED" {
		log.Fatal("pinned workflow did not complete")
	}
	api := transport.MountAPI(http.NotFoundHandler(), transport.AccessHandler(db, p, login), nil)
	mux := http.NewServeMux()
	mux.Handle("/", api)
	mux.HandleFunc("GET /ready", func(w http.ResponseWriter, r *http.Request) {
		if db.CheckPack(r.Context(), p) != nil {
			w.WriteHeader(503)
			return
		}
		fmt.Fprint(w, runtime.GOOS, " ", pack.Selector())
	})
	s := http.Server{Handler: mux, TLSConfig: &tls.Config{Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS12}, ReadHeaderTimeout: 4 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 15 * time.Second}
	if s.ServeTLS(listener, "", "") != nil {
		log.Fatal("host stopped")
	}
}
