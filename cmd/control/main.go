// Command control runs one mutually authenticated role of a deployed cell.
// Tenant, namespace, Domain Pack and operator features are deployment
// configuration. The cell has no financial adapter or development issuer.
//
// The command has two builds (ADR 008). The default links the process
// management module. With -tags core it is the orchestration core alone.
// compose.go and compose_core.go hold the difference, and nothing else in
// this package may depend on the build.
package main

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go/jetstream"

	"example.com/tessora/internal/store"
	"example.com/tessora/internal/telemetry"
	"example.com/tessora/internal/transport"
	"example.com/tessora/internal/workload"
)

func main() {
	if len(os.Args) != 2 {
		os.Exit(2)
	}
	role := os.Args[1]
	switch role {
	case "ready", "live":
		if !workload.Probe(role) {
			os.Exit(1)
		}
		return
	case "api", "scheduler", "dispatcher", "migration":
	default:
		os.Exit(2)
	}
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, nil)).With("role", role))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// The migration job needs only its identity. It mounts no Pack file.
	d := deployment{}
	var err error
	if role == "migration" {
		d.cell, err = workload.FromEnv()
	} else {
		d, err = configure(os.Getenv, time.Now())
	}
	if err != nil {
		slog.Error("deployment configuration rejected")
		os.Exit(1)
	}
	cfg, err := d.cell.Identity(role)
	if err != nil {
		slog.Error("identity unavailable")
		os.Exit(1)
	}
	if err = run(ctx, role, cfg, d); err != nil && ctx.Err() == nil {
		slog.Error("control role unavailable")
		os.Exit(1)
	}
}

func run(parent context.Context, role string, cfg *tls.Config, d deployment) error {
	ctx, cancel := context.WithDeadline(parent, cfg.Certificates[0].Leaf.NotAfter)
	defer cancel()
	poolCfg, err := writerConfig(role, cfg, os.Getenv("TESSORA_POSTGRES_PEERS"))
	if err != nil {
		return err
	}
	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		return err
	}
	defer pool.Close()
	if role == "migration" {
		return migrate(ctx, pool, "/migrations")
	}
	db := compose(d.store(store.Store{Pool: pool, ID: rand.Text}))
	service := store.Principal{Tenant: d.cell.Tenant, Namespace: d.cell.Namespace, Actor: role}
	if err = db.CheckBinding(ctx, service, role); err != nil {
		return err
	}
	var login http.Handler
	if role == "api" && d.oidc != nil {
		oidc, e := d.login()
		if e != nil {
			return e
		}
		scope := store.Principal{Tenant: d.cell.Tenant, Namespace: d.cell.Namespace, Actor: "identity-service"}
		if login, err = transport.Login(ctx, db, scope, oidc); err != nil {
			return err
		}
	}
	q, tp, err := telemetry.Install(ctx, role, 256)
	if err != nil {
		return err
	}
	defer func() {
		c, stop := context.WithTimeout(context.Background(), 3*time.Second)
		defer stop()
		_ = tp.Shutdown(c)
	}()
	nc, err := workload.Connect(cfg)
	if err != nil {
		return err
	}
	defer nc.Close()
	js, err := jetstream.New(nc)
	if err != nil {
		return err
	}
	b := transport.Broker{StreamReplicas: 3, JS: js, DB: db, Service: service, Workers: map[string]store.Principal{}}
	// The built-in pools and the pools of the configured Pack.
	pools := db.Pack.Pools()
	for _, name := range pools {
		b.Workers[name] = store.Principal{Tenant: service.Tenant, Namespace: service.Namespace, Actor: "worker-" + name, Pool: name}
	}
	for _, name := range d.sidecarOnly {
		if _, ok := b.Workers[name]; !ok {
			return fmt.Errorf("TESSORA_SIDECAR_ONLY_POOLS names %q, which is not a pool of this cell", name)
		}
	}
	for name := range d.poolLimits {
		if _, ok := b.Workers[name]; !ok {
			return fmt.Errorf("TESSORA_POOL_LIMITS names %q, which is not a pool of this cell", name)
		}
	}
	if role == "scheduler" && db.PackCatalog != nil {
		// A host startup operation, as on the lab server. The first start
		// records the approved release. A later start must match it, or a
		// change staged by an operator. Peers wait in readiness below.
		if err = db.AdoptPack(ctx, service); err != nil {
			return err
		}
	}
	ready := func(c context.Context) bool {
		if db.CheckBinding(c, service, role) != nil || !nc.IsConnected() || db.CheckPack(c, service) != nil || db.CheckReviewPolicy(c, service) != nil {
			return false
		}
		if _, e := pool.Exec(c, "SELECT h.traceparent,o.tracestate FROM wf.history h,wf.outbox o,wf.retirement,wf.recovery_fence,wf.sweep_retry,wf.runtime_desired,wf.runtime_session LIMIT 0"); e != nil {
			return false
		}
		return b.Ready(c)
	}
	failed := make(chan error, 4)
	go func() { failed <- workload.Probes(ctx, cfg, ready) }()
	go func() { failed <- workload.Serve(ctx, cfg, ":9443", d.cell.Metrics(metrics(db, service, q))) }()
	for {
		c, stop := context.WithTimeout(ctx, 2*time.Second)
		ok := ready(c)
		stop()
		if ok {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case e := <-failed:
			return e
		case <-time.After(2 * time.Second):
		}
	}
	slog.Info("control role started", "composition", composition)
	switch role {
	case "api":
		// The worker Runtime protocol of ADR 005, served over NATS. A
		// replica that is not ready leaves the requests to its peers.
		runtimes := transport.RuntimeService{NC: nc, DB: db, Service: service, Workers: b.Workers, SidecarOnly: d.sidecarOnly}
		go func() {
			_ = runtimes.Run(ctx, ready)
		}()
		api := http.NewServeMux()
		// The canary's synthetic runs, and the entry by which an outside
		// system that the deployment lists answers a wait (ADR 008).
		api.Handle("/", telemetry.HTTP(transport.CellReplies(db, d.cell, d.replyRoles, transport.StagingHandler(db, d.cell))))
		api.HandleFunc("GET /worker-ready", func(w http.ResponseWriter, r *http.Request) {
			// The canary alone. A worker asks its Runtime, not this API.
			if !d.cell.Authorize(r, "canary") {
				w.WriteHeader(403)
				return
			}
			if !ready(r.Context()) {
				w.WriteHeader(503)
			}
		})
		stopped := make(chan struct{}, 2)
		go func() {
			defer func() { stopped <- struct{}{} }()
			failed <- workload.Serve(ctx, cfg, ":8443", api)
		}()
		listeners := 1
		if login != nil {
			// Members sign in with OIDC and hold no workload certificate.
			// This listener proves the server only. Every route on it
			// requires a member session.
			scope := store.Principal{Tenant: d.cell.Tenant, Namespace: d.cell.Namespace, Actor: "operator-api"}
			members := cfg.Clone()
			members.ClientAuth, members.ClientCAs = tls.NoClientCert, nil
			listeners = 2
			go func() {
				defer func() { stopped <- struct{}{} }()
				failed <- workload.Serve(ctx, members, ":8444", telemetry.HTTP(transport.OperatorHandler(db, scope, login, func(pool string, generation int64) {
					if e := runtimes.Hint(pool, generation); e != nil {
						slog.Warn("runtime hint not published", "pool", pool, "error", e.Error())
					}
				})))
			}()
		}
		select {
		case <-ctx.Done():
			for range listeners {
				<-stopped
			}
			return ctx.Err()
		case e := <-failed:
			return e
		}
	case "dispatcher":
		dispatcher, e := transport.NewDispatcher([]transport.Partition{{Broker: b, Class: "interactive", Weight: 1, Cost: 1}}, 32)
		if e != nil {
			return e
		}
		go dispatcher.Run(ctx, func(error) { slog.Warn("dispatch delayed") })
	case "scheduler":
		go db.MaintainRetries(ctx, service, func(_ int, err error) {
			if err != nil {
				slog.Warn("retry cleanup delayed")
			}
		})
		consumer, e := js.Consumer(ctx, "RESULTS", "kernel-"+service.Tenant)
		if e != nil {
			return e
		}
		go b.RunResults(ctx, consumer, func(_ jetstream.Msg, err error) {
			if err != nil {
				slog.Warn("result consumption delayed")
			}
		})
		go func() {
			tick := time.NewTicker(250 * time.Millisecond)
			defer tick.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-tick.C:
					if _, err := db.Drain(ctx, service, 32); err != nil {
						slog.Warn("timer sweep delayed")
					}
				}
			}
		}()
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case err := <-failed:
		return err
	}
}

func metrics(db store.Store, p store.Principal, q *telemetry.Queue) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		stats, err := db.Backlog(ctx, p)
		if err != nil {
			w.WriteHeader(503)
			return
		}
		q.ServeHTTP(w, r)
		for _, s := range stats {
			fmt.Fprintf(w, "tessora_pending{pool=%q,class=\"interactive\"} %d\ntessora_oldest_seconds{pool=%q,class=\"interactive\"} %.3f\n", s.Pool, s.Pending, s.Pool, s.Oldest)
		}
	})
}

// The first migration that records itself in wf_meta.migration.
const ledgerVersion = 36

// Upgrade an R02 database. Each additive migration contains BEGIN/COMMIT.
// Serialize jobs and resume a partial rollout. Without a ledger the database
// predates it: find the applied steps by their committed DDL, once. After
// that the ledger alone decides. New migrations need no entry here.
func migrate(ctx context.Context, pool *pgxpool.Pool, dir string) error {
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	if _, err = conn.Exec(ctx, "SELECT pg_advisory_lock(520031)"); err != nil {
		return err
	}
	defer conn.Exec(ctx, "SELECT pg_advisory_unlock(520031)")
	var ledger bool
	if err = conn.QueryRow(ctx, "SELECT to_regclass('wf_meta.migration') IS NOT NULL").Scan(&ledger); err != nil {
		return err
	}
	if !ledger {
		if err = applyUnrecorded(ctx, conn, dir); err != nil {
			return err
		}
	}
	files, err := filepath.Glob(filepath.Join(dir, "[0-9][0-9][0-9]_*.sql"))
	if err != nil {
		return err
	}
	// Glob sorts by name, and the number is the prefix.
	for _, file := range files {
		number, name, _ := strings.Cut(strings.TrimSuffix(filepath.Base(file), ".sql"), "_")
		version, e := strconv.Atoi(number)
		if e != nil {
			return e
		}
		if version < ledgerVersion {
			continue
		}
		if version > ledgerVersion || ledger {
			done, e := recorded(ctx, conn, version, name)
			if e != nil {
				return e
			}
			if done {
				continue
			}
		}
		if err = apply(ctx, conn, file); err != nil {
			return err
		}
		done, e := recorded(ctx, conn, version, name)
		if e != nil {
			return e
		}
		if !done {
			return fmt.Errorf("migration %s did not record itself", filepath.Base(file))
		}
	}
	return nil
}

// A version recorded under another name means two different histories.
func recorded(ctx context.Context, conn *pgxpool.Conn, version int, name string) (bool, error) {
	var got string
	err := conn.QueryRow(ctx, "SELECT name FROM wf_meta.migration WHERE version=$1", version).Scan(&got)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err == nil && got != name {
		err = fmt.Errorf("migration %d is recorded as %s, not %s", version, got, name)
	}
	return err == nil, err
}

func apply(ctx context.Context, conn *pgxpool.Conn, file string) error {
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	_, err = conn.Exec(ctx, string(data))
	return err
}

// This list ends at 035. Do not extend it.
func applyUnrecorded(ctx context.Context, conn *pgxpool.Conn, dir string) error {
	for _, m := range []struct{ file, check string }{
		{"010_operations.sql", "SELECT to_regclass('wf.recovery_fence') IS NOT NULL"},
		{"011_links.sql", "SELECT EXISTS(SELECT FROM pg_attribute WHERE attrelid='wf.history'::regclass AND attname='traceparent' AND NOT attisdropped)"},
		{"012_reader_retry.sql", "SELECT EXISTS(SELECT FROM pg_attribute WHERE attrelid='wf.timers'::regclass AND attname='reader_retry_at' AND NOT attisdropped)"},
		{"013_workflow_versions.sql", "SELECT to_regclass('wf.workflow_version') IS NOT NULL"},
		{"014_pack_lifecycle.sql", "SELECT to_regclass('wf.pack_event') IS NOT NULL"},
		{"015_reliability.sql", "SELECT to_regclass('wf.sweep_retry') IS NOT NULL AND EXISTS(SELECT FROM pg_attribute WHERE attrelid='wf.children'::regclass AND attname='generation' AND NOT attisdropped) AND EXISTS(SELECT FROM pg_attribute WHERE attrelid='wf.timers'::regclass AND attname='restart_pending' AND NOT attisdropped)"},
		{"016_sweep_cleanup.sql", "SELECT to_regclass('wf.sweep_retention') IS NOT NULL AND has_table_privilege('tessora_runtime','wf.sweep_retry','DELETE')"},
		{"017_retry_policy.sql", "SELECT EXISTS(SELECT FROM pg_policy WHERE polrelid='wf.sweep_retry'::regclass AND polname='obsolete_only' AND polcmd='d' AND NOT polpermissive)"},
		{"018_incident_review.sql", "SELECT to_regclass('wf.incident_policy') IS NOT NULL AND to_regclass('wf.reconciliation_record') IS NOT NULL AND EXISTS (SELECT FROM pg_policy WHERE polrelid='wf.history'::regclass AND polname='reviewed_waiver' AND NOT polpermissive AND polcmd='a')"},
		{"019_effect_series.sql", "SELECT to_regclass('wf.effect_series') IS NOT NULL AND to_regclass('wf.effect_event') IS NOT NULL AND to_regclass('wf.effect_attestation') IS NOT NULL AND to_regclass('wf.workflow_referral') IS NOT NULL"},
		{"020_effect_approval.sql", "SELECT count(*)=2 FROM pg_attribute WHERE attrelid=to_regclass('wf.effect_approval') AND attname IN ('authorized_by','authorized_at') AND NOT attisdropped"},
		{"021_pack_permit.sql", "SELECT to_regclass('wf.pack_permit') IS NOT NULL"},
		{"022_pack_publisher.sql", "SELECT to_regclass('wf.pack_publisher') IS NOT NULL"},
		{"023_triggers.sql", "SELECT to_regclass('wf.trigger_cursor') IS NOT NULL AND to_regclass('wf.trigger_firing') IS NOT NULL"},
		{"024_trigger_events.sql", "SELECT to_regclass('wf.trigger_version') IS NOT NULL AND to_regclass('wf.trigger_consent') IS NOT NULL"},
		{"025_trigger_governance.sql", "SELECT to_regclass('wf.trigger_capacity') IS NOT NULL AND to_regclass('wf.trigger_keys') IS NOT NULL AND to_regclass('wf.trigger_archive') IS NOT NULL"},
		{"026_distributed.sql", "SELECT to_regclass('wf.trigger_transition') IS NOT NULL AND to_regclass('wf.trigger_replica') IS NOT NULL AND to_regclass('wf.trigger_drain') IS NOT NULL AND to_regclass('wf.restore_check') IS NOT NULL"},
		{"027_handoff.sql", "SELECT to_regclass('wf.restore_target') IS NOT NULL AND EXISTS(SELECT FROM pg_attribute WHERE attrelid='wf.restore_check'::regclass AND attname='authority')"},
		{"028_dataflow.sql", "SELECT to_regclass('wf.flow_object') IS NOT NULL AND to_regclass('wf.flow_pin') IS NOT NULL"},
		{"029_chain.sql", "SELECT to_regclass('wf.chain_position') IS NOT NULL AND to_regclass('wf.chain_batch') IS NOT NULL AND to_regprocedure('wf.chain_complete()') IS NOT NULL AND to_regclass('wf.chain_next') IS NOT NULL"},
		{"030_dense.sql", "SELECT to_regclass('wf.chain_structural') IS NOT NULL AND to_regprocedure('wf.stamp_layout()') IS NOT NULL AND to_regprocedure('wf.invalidate_layout()') IS NOT NULL AND to_regprocedure('wf.protect_ledger()') IS NOT NULL"},
		{"031_live.sql", "SELECT EXISTS(SELECT FROM pg_attribute WHERE attrelid='wf.history'::regclass AND attname='live_prefix' AND NOT attisdropped) AND EXISTS(SELECT FROM pg_trigger WHERE tgrelid='wf.runs'::regclass AND tgname='guard_live' AND tgenabled IN ('O','A') AND tgfoid=to_regprocedure('wf.guard_live()')) AND EXISTS(SELECT FROM pg_attribute WHERE attrelid='wf.runs'::regclass AND attname='live_epoch' AND NOT attisdropped)"},
		{"032_closed.sql", "SELECT EXISTS(SELECT FROM pg_trigger WHERE tgrelid='wf.runs'::regclass AND tgname='freeze_closed' AND tgenabled IN ('O','A') AND tgfoid=to_regprocedure('wf.freeze_closed()')) AND EXISTS(SELECT FROM pg_trigger WHERE tgrelid='wf.history'::regclass AND tgname='check_closed_append' AND tgenabled IN ('O','A') AND tgfoid=to_regprocedure('wf.check_closed_append()')) AND to_regclass('wf.transition_events') IS NOT NULL"},
		{"033_upgrade.sql", "SELECT to_regclass('wf.upgrade_job') IS NOT NULL AND to_regclass('wf.upgrade_item') IS NOT NULL AND to_regclass('wf.upgrade_log') IS NOT NULL AND to_regclass('wf.one_drain') IS NOT NULL"},
		{"034_auto_upgrade.sql", "SELECT to_regclass('wf.upgrade_auto') IS NOT NULL AND to_regclass('wf.upgrade_due') IS NOT NULL AND to_regclass('wf.upgrade_takeover') IS NOT NULL"},
		{"035_traffic.sql", "SELECT to_regclass('wf.upgrade_traffic') IS NOT NULL AND to_regclass('wf.traffic_start') IS NOT NULL AND to_regclass('wf.traffic_stop') IS NOT NULL AND to_regclass('wf.traffic_totals') IS NOT NULL"},
	} {
		var applied bool
		if err := conn.QueryRow(ctx, m.check).Scan(&applied); err != nil {
			return err
		}
		if applied {
			continue
		}
		if err := apply(ctx, conn, filepath.Join(dir, m.file)); err != nil {
			return err
		}
	}
	return nil
}

func writerConfig(role string, cfg *tls.Config, seed string) (*pgxpool.Config, error) {
	peers, err := workload.DataPeers(seed, "postgres", 2)
	if err != nil {
		return nil, err
	}
	poolCfg, err := pgxpool.ParseConfig("postgres://" + role + "@postgres.data.svc/tessora?sslmode=verify-full&target_session_attrs=read-write")
	if err != nil {
		return nil, err
	}
	poolCfg.ConnConfig.TLSConfig = cfg.Clone()
	poolCfg.ConnConfig.TLSConfig.ServerName = "postgres.data.svc"
	poolCfg.ConnConfig.Fallbacks = nil
	poolCfg.MaxConns = 8

	conn := poolCfg.ConnConfig
	conn.Host = peers[0]
	conn.ConnectTimeout = 2 * time.Second
	for _, host := range peers[1:] {
		conn.Fallbacks = append(conn.Fallbacks, &pgconn.FallbackConfig{Host: host, Port: conn.Port, TLSConfig: conn.TLSConfig.Clone()})
	}
	return poolCfg, nil
}
