// Command server runs a single loopback-only scheduler for the synthetic lab.
package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"example.com/tessora/examples/erp"
	"example.com/tessora/examples/packs"
	"example.com/tessora/examples/procurement/storage"
	"example.com/tessora/examples/reservation"
	shipmentadapter "example.com/tessora/examples/shipment"
	"example.com/tessora/internal/bpm"
	"example.com/tessora/sdk/go/effect"

	"example.com/tessora/internal/blob"
	"example.com/tessora/internal/domainpack"
	"example.com/tessora/internal/registry"
	"example.com/tessora/internal/store"
	"example.com/tessora/internal/telemetry"
	"example.com/tessora/internal/transport"
	"example.com/tessora/internal/workload"
)

func secret(name string) string {
	b, err := os.ReadFile("/server/" + name)
	if err != nil || len(b) == 0 {
		log.Fatal("missing development credential")
	}
	return string(b)
}

var replyRole = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,62}$`)

// replySessions gives each outside system that answers a wait its own
// session (ADR 008, section 8). TESSORA_REPLY_ROLES lists the roles, and the
// credential of a role is the file reply-ROLE. Such a session reaches the
// reply entry only, and a flow decides which waits its role may answer.
func replySessions(roles string, taken map[string]store.Principal, credential func(string) string) (map[string]store.Principal, error) {
	out := map[string]store.Principal{}
	if roles == "" {
		return out, nil
	}
	for _, role := range strings.Split(roles, ",") {
		token := ""
		if replyRole.MatchString(role) {
			token = credential("reply-" + role)
		}
		_, used := taken[token]
		_, twice := out[token]
		if token == "" || used || twice {
			return nil, errors.New("invalid reply role or credential")
		}
		out[token] = store.Principal{Tenant: "acme", Namespace: "lab", Actor: "reply-" + role, Role: role}
	}
	return out, nil
}

func supportsShipment(p *domainpack.Pack) bool {
	return p.Extensions().Has("procurement.shipment") && p.SignalSource() == "shipment"
}

func configuredApplication(name, erpDir, shipmentKey, issuer string) (*domainpack.Pack, error) {
	if erpDir != "" && issuer == "" {
		return nil, errors.New("fixture ERP requires OIDC")
	}
	return configuredPack(name, erpDir, shipmentKey)
}

func configuredPack(name, erpDir, shipmentKey string) (*domainpack.Pack, error) {
	p, err := packs.Load(name)
	if err != nil {
		return nil, err
	}
	features := p.Extensions()
	if erpDir != "" && (!storage.Supports(p) || !features.Has("agent.catalog")) || shipmentKey != "" && !supportsShipment(p) {
		return nil, errors.New("configured adapters are unsupported by the selected domain pack")
	}
	if erpDir != "" {
		if _, err := p.AgentDigest(); err != nil {
			return nil, err
		}
	}
	return p, nil
}

func shipmentHandler(db store.Store, scope store.Principal, key string, credential func(string) string) (http.Handler, error) {
	if key == "" {
		return nil, nil
	}
	if !supportsShipment(db.Pack) {
		return nil, errors.New("shipment unsupported by the selected domain pack")
	}
	pub, err := base64.StdEncoding.DecodeString(key)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return nil, errors.New("invalid shipment verification key")
	}
	return transport.SignalHandler(db, scope, credential("shipment"), pub, "shipment", shipmentadapter.Handler), nil
}

func main() {
	if len(os.Args) == 2 && os.Args[1] == "init" {
		provision()
		return
	}
	port := os.Getenv("PORT")
	if port != "8081" {
		port = "8080"
	}
	if len(os.Args) == 2 {
		switch os.Args[1] {
		case "ready", "live", "metrics":
			resp, err := (&http.Client{Timeout: 2 * time.Second}).Get("http://127.0.0.1:" + port + "/" + os.Args[1])
			if err != nil || resp.StatusCode != 200 {
				os.Exit(1)
			}
			defer resp.Body.Close()
			io.Copy(os.Stdout, resp.Body)
			return
		default:
			os.Exit(2)
		}
	}
	chat, err := configuredChatAdapter(os.Getenv("TESSORA_CHAT_ADAPTER"))
	if err != nil {
		log.Fatal(err)
	}
	erpDir, shipmentKey := os.Getenv("TESSORA_FIXTURE_ERP_DIR"), os.Getenv("TESSORA_SHIPMENT_PUBLIC_KEY")
	pack, err := configuredApplication(os.Getenv("TESSORA_DOMAIN_PACK"), erpDir, shipmentKey, os.Getenv("TESSORA_OIDC_ISSUER"))
	if err != nil {
		log.Fatal(err)
	}
	ctx := context.Background()
	queue, tp, err := telemetry.Install(ctx, "control", 256)
	if err != nil {
		log.Fatal("telemetry initialization failed")
	}
	defer tp.Shutdown(ctx)
	if _, err := registry.Development(); err != nil {
		log.Fatal("catalog verification failed")
	}
	pool, err := pgxpool.New(ctx, "postgres://scheduler:"+secret("db")+"@postgres/postgres?sslmode=disable&target_session_attrs=read-write")
	if err != nil || pool.Ping(ctx) != nil {
		log.Fatal("database unavailable")
	}
	defer pool.Close()
	db := bpm.Install(store.Store{WorkflowRecovery: os.Getenv("TESSORA_WORKFLOW_RECOVERY") == "1", WorkflowVersions: os.Getenv("TESSORA_WORKFLOW_VERSIONS") == "1", Pack: pack, Pool: pool, ID: rand.Text})
	if db.PoolLimits, err = store.ParsePoolLimits(os.Getenv("TESSORA_POOL_LIMITS")); err != nil {
		log.Fatal("invalid pool limits")
	}
	if raw := os.Getenv("TESSORA_CONTINUE_AFTER"); raw != "" {
		db.ContinueAfter, err = strconv.Atoi(raw)
		if err != nil || !db.WorkflowRecovery || db.ContinueAfter < 4 || db.ContinueAfter > 4096 {
			log.Fatal("invalid workflow continuation threshold")
		}
	}
	if raw := os.Getenv("TESSORA_CONTINUE_MIXED"); raw != "" && raw != "0" {
		if raw != "1" || db.ContinueAfter < 4 {
			log.Fatal("mixed continuation requires a workflow continuation threshold")
		}
		db.AutoMixed = true
	}
	if endpoint := os.Getenv("TESSORA_S3_ENDPOINT"); endpoint != "" {
		db.Objects, err = blob.Open(ctx, endpoint, "tessora", secret("s3"), endpoint != "objects:8333")
		if err != nil {
			log.Fatal("object store unavailable")
		}
	}
	nc, err := workload.ConnectBroker(nats.DefaultURL, nats.UserInfo("scheduler", secret("broker")))
	if err != nil {
		log.Fatal("broker unavailable")
	}
	defer nc.Close()
	js, err := jetstream.New(nc)
	if err != nil {
		log.Fatal("JetStream unavailable")
	}
	service := store.Principal{Tenant: "acme", Namespace: "lab", Actor: "scheduler-" + rand.Text()}
	if raw, ok := os.LookupEnv("TESSORA_RECONCILIATION_KEY"); ok {
		if !db.WorkflowRecovery || !store.ValidReconciliationKey(raw) {
			log.Fatal("incident review requires workflow recovery and a valid dedicated public key")
		}
		db.ReconciliationKey = raw
	}
	// Optional lookup only. Submission requires a separate trusted host
	// with explicit approval checks. HTTP never accepts provider material.
	if dir, ok := os.LookupEnv("TESSORA_RESERVATION_DIR"); ok {
		resolved, e := filepath.EvalSymlinks(dir)
		st, statErr := os.Stat(dir)
		if db.ReconciliationKey == "" || e != nil || statErr != nil || !st.IsDir() || st.Mode().Perm()&0077 != 0 || !filepath.IsAbs(dir) || dir != resolved {
			log.Fatal("reservation example requires a dedicated physical directory and reconciliation key")
		}
		db.Effects = &store.EffectRuntime{Providers: map[string]effect.Provider{reservation.Version: reservation.Fixture{Directory: dir}}}
	}
	if db.WorkflowRecovery && (os.Getenv("TESSORA_OIDC_ISSUER") == "" || os.Getenv("TESSORA_TENANT") != service.Tenant || os.Getenv("TESSORA_NAMESPACE") != service.Namespace) {
		log.Fatal("workflow recovery requires scoped OIDC")
	}
	if os.Getenv("TESSORA_PACK_FILE") != "" && pack.Permit().Digest == "" && os.Getenv("TESSORA_PACK_LEGACY_DEV") != "1" {
		log.Fatal("unsigned external packs require explicit legacy development mode")
	}
	if os.Getenv("TESSORA_PACK_FILE") != "" && os.Getenv("TESSORA_PACK_MANAGEMENT") != "1" {
		log.Fatal("external packs require managed activation")
	}
	switch os.Getenv("TESSORA_PACK_MANAGEMENT") {
	case "", "0":
	case "1":
		if pack == nil || os.Getenv("TESSORA_OIDC_ISSUER") == "" || os.Getenv("TESSORA_TENANT") != service.Tenant || os.Getenv("TESSORA_NAMESPACE") != service.Namespace {
			log.Fatal("pack management requires pack and scoped OIDC")
		}
		db.PackCatalog, err = packs.Catalog()
		if err != nil {
			log.Fatal("invalid pack catalog")
		}
	default:
		log.Fatal("invalid pack management flag")
	}
	var scope store.Principal
	var login http.Handler
	if issuer := os.Getenv("TESSORA_OIDC_ISSUER"); issuer != "" {
		scope = store.Principal{Tenant: os.Getenv("TESSORA_TENANT"), Namespace: os.Getenv("TESSORA_NAMESPACE"), Actor: "identity-service"}
		cfg := transport.OIDCConfig{Issuer: issuer, ClientID: os.Getenv("TESSORA_OIDC_CLIENT_ID"), RedirectURL: os.Getenv("TESSORA_OIDC_REDIRECT_URL")}
		if file := os.Getenv("TESSORA_OIDC_SECRET_FILE"); file != "" {
			data, err := os.ReadFile(file)
			if err != nil {
				log.Fatal("missing OIDC credential")
			}
			cfg.ClientSecret = strings.TrimSpace(string(data))
		}
		login, err = transport.Login(ctx, db, scope, cfg)
		if err != nil {
			log.Fatal("OIDC initialization failed")
		}
	}
	b := transport.Broker{RedeliverEcho: os.Getenv("M1_FAILURES") == "1", JS: js, DB: db, Service: service, Workers: map[string]store.Principal{}}
	sessions := map[string]store.Principal{secret("user"): {Tenant: "acme", Namespace: "lab", Actor: "lab-user"}}
	for _, name := range pack.Pools() {
		p := store.Principal{Tenant: "acme", Namespace: "lab", Actor: "worker-" + name, Pool: name}
		token := secret(name)
		if _, exists := sessions[token]; exists || token == "" {
			log.Fatal("worker requires unique session")
		}
		sessions[token] = p
		b.Workers[name] = p
	}
	startup := db
	if dir := erpDir; dir != "" {
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() || db.Objects == nil || scope.Tenant != service.Tenant || scope.Namespace != service.Namespace {
			log.Fatal("fixture ERP requires shared storage and the lab scheduler scope")
		}

		startup.Application = storage.Adapter{Provider: &erp.Fixture{Dir: dir}}
	}
	switch os.Getenv("TESSORA_JETSTREAM_REPLICAS") {
	case "", "1":
	case "3":
		b.StreamReplicas = 3
	default:
		log.Fatal("unsupported JetStream replication")
	}
	host := b
	host.DB = startup
	if err = db.CheckBinding(ctx, service, "scheduler"); err != nil || db.CheckReviewPolicy(ctx, service) != nil {
		log.Fatal("primary scheduler database scope unavailable")
	}
	c, err := host.SetupHost(ctx)
	if err != nil {
		log.Fatal("broker or reader startup failed")
	}
	go b.RunResults(ctx, c, func(msg jetstream.Msg, err error) {
		if err != nil {
			log.Print("result consumption delayed")
		} else if meta, e := msg.Metadata(); e == nil && meta.NumDelivered > 1 {
			log.Printf("result redelivery handled, delivery %d", meta.NumDelivered)
		}
	})
	health := new(schedulerHealth)
	readSecondary := func(name string) string {
		raw, err := os.ReadFile("/server/" + name)
		if err != nil {
			return ""
		}
		return string(raw)
	}
	ingress := new(tenantIngress)
	if err = startScheduling(ctx, b, schedulerHost{ingress: ingress, postgres: "postgres:5432", broker: nats.DefaultURL, credential: readSecondary, health: health}); err != nil {
		log.Fatal("scheduler configuration failed")
	}

	repliers, err := replySessions(os.Getenv("TESSORA_REPLY_ROLES"), sessions, secret)
	if err != nil {
		log.Fatal(err)
	}
	core := transport.Replies(db, repliers, transport.Traffic(db, sessions, transport.FlowObjects(db, sessions, transport.Handler(db, sessions))))
	var access http.Handler
	// The agent workers of the lab, each by its broker identity.
	var agentDesk *transport.AgentDesk
	agentNames := []string{"agent1", "agent2"}
	if login != nil {
		if db.Objects != nil {
			go func() {
				ticker := time.NewTicker(time.Hour)
				defer ticker.Stop()
				for {
					if err := db.Sweep(ctx, scope); err != nil {
						log.Print("artifact sweep failed")
					}
					<-ticker.C
				}
			}()
		}
		accessDB := db
		if dir := erpDir; dir != "" {
			adapter := startup
			adapter.Agents = true
			agentBroker := b
			agentBroker.DB = adapter
			desk, err := agentBroker.AgentDesk(ctx)
			if err != nil {
				log.Fatal("agent startup failed")
			}
			for _, name := range agentNames {
				if _, pool := b.Workers[name]; pool {
					log.Fatal("an agent and a pool share a name")
				}
			}
			// ADR 007: an agent has no HTTP binding and no API token. It
			// calls its sidecar, which asks over the Runtime protocol.
			agentDesk = desk
			go func() {
				ticker := time.NewTicker(time.Second)
				defer ticker.Stop()
				for range ticker.C {
					if err := adapter.RecoverAgent(ctx, service); err != nil {
						log.Print("agent recovery failed")
					}
					if err := adapter.ProcessEffect(ctx, service); err != nil {
						log.Print("fixture effect processing failed")
					}
				}
			}()
			accessDB = adapter
		}
		access = transport.AccessWithAdapter(accessDB, scope, login, chat)
	}
	shipment, err := shipmentHandler(db, service, shipmentKey, secret)
	if err != nil {
		log.Fatal(err)
	}
	handler := transport.MountAPI(core, access, shipment)
	routes := http.NewServeMux()
	routes.Handle("/tenants/{tenant}/", ingress)
	routes.Handle("/", telemetry.HTTP(handler))
	if err := mountTriggers(ctx, b, routes, os.Getenv("TESSORA_TRIGGERS_FILE")); err != nil {
		log.Fatal("trigger startup failed")
	}
	routes.Handle("/metrics", health.metrics(queue))
	routes.HandleFunc("/live", func(http.ResponseWriter, *http.Request) {})
	ready := func(parent context.Context) bool {
		c, cancel := context.WithTimeout(parent, time.Second)
		defer cancel()
		if _, e := pool.Exec(c, "SELECT h.traceparent,c.generation,t.restart_pending FROM wf.history h,wf.sweep_retry,wf.children c,wf.timers t,wf.runtime_desired,wf.runtime_session LIMIT 0"); e != nil || !nc.IsConnected() || db.CheckPack(c, service) != nil {
			return false
		}
		// A secondary outage must not block the primary. Backlogged
		// workers still need readiness to drain already published work.
		if os.Getenv("TESSORA_SCHEDULER_DISTRIBUTED") == "1" && (len(health.slots) == 0 || !health.slots[0].healthy(time.Now())) {
			return false
		}
		return db.CheckBinding(c, service, "scheduler") == nil && db.CheckReviewPolicy(c, service) == nil && b.Ready(c)
	}
	routes.HandleFunc("/ready", func(w http.ResponseWriter, r *http.Request) {
		if !ready(r.Context()) {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	})
	// The worker Runtime protocol of ADR 005. A host that is not ready, a
	// retired one for example, leaves its pools' requests to its peers.
	for name := range db.PoolLimits {
		if _, ok := b.Workers[name]; !ok {
			log.Fatalf("TESSORA_POOL_LIMITS names %q, which is not a pool", name)
		}
	}
	var sidecarOnly []string
	if raw := os.Getenv("TESSORA_SIDECAR_ONLY_POOLS"); raw != "" {
		sidecarOnly = strings.Split(raw, ",")
		for _, name := range sidecarOnly {
			if _, ok := b.Workers[name]; !ok {
				log.Fatalf("TESSORA_SIDECAR_ONLY_POOLS names %q, which is not a pool", name)
			}
		}
	}
	go func() {
		runtimes := transport.RuntimeService{NC: nc, DB: db, Service: service, Workers: b.Workers, SidecarOnly: sidecarOnly}
		if agentDesk != nil {
			runtimes.Agents, runtimes.Desk = agentNames, agentDesk
		}
		_ = runtimes.Run(ctx, ready)
	}()
	server := http.Server{Addr: "127.0.0.1:" + port, Handler: routes, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 30 * time.Second}
	log.Printf("lab scheduler listening on %s", server.Addr)
	log.Fatal(server.ListenAndServe())
}
