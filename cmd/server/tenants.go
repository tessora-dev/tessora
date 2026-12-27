package main

import (
	"context"
	"crypto/rand"

	"log"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"example.com/tessora/internal/store"
	"example.com/tessora/internal/transport"
	"example.com/tessora/internal/workload"
)

// Additional plain-engine lab scopes are provisioned by the host. Never
// infer a tenant from an HTTP call, payload, queue or database inventory.
func extraTenants(raw, primary string) ([]string, error) {
	if raw == "" {
		return nil, nil
	}
	names := strings.Split(raw, ",")
	if len(names) > 63 {
		return nil, store.ErrDenied
	}
	allowed := regexp.MustCompile("^[a-z][a-z0-9_]{0,30}$")
	seen := map[string]bool{primary: true}
	for _, name := range names {
		if !allowed.MatchString(name) || seen[name] {
			return nil, store.ErrDenied
		}
		seen[name] = true
	}
	return names, nil
}

type schedulerHost struct {
	postgres, broker, database string
	credential                 func(string) string
	health                     *schedulerHealth
}

// On a dedicated cell verify the authenticated login and every workflow
// table before starting work. Never infer authorization from the GUCs.
func checkBinding(ctx context.Context, b transport.Broker, login string) error {
	var ok bool
	err := b.DB.Pool.QueryRow(ctx, `SELECT session_user::text=$1 AND current_user=session_user
 AND EXISTS (SELECT FROM wf_security.binding b JOIN pg_roles r ON b.login_oid=r.oid
 WHERE b.login=session_user AND r.rolname=session_user AND b.tenant=$2 AND b.ns=$3
 AND r.rolcanlogin AND NOT (r.rolsuper OR r.rolbypassrls OR r.rolcreaterole))
 AND has_table_privilege('wf.sweep_retry','DELETE')
 AND NOT EXISTS (SELECT FROM pg_class c WHERE c.relnamespace='wf'::regnamespace
 AND c.relkind IN ('r','p') AND (NOT c.relrowsecurity OR NOT c.relforcerowsecurity
 OR pg_has_role(c.relowner,'MEMBER')
 OR NOT EXISTS (SELECT FROM pg_policy p WHERE p.polrelid=c.oid
 AND p.polname='login_scope' AND NOT p.polpermissive AND p.polcmd='*' AND 0=ANY(p.polroles))))`,
		login, b.Service.Tenant, b.Service.Namespace).Scan(&ok)
	if err != nil {
		return err
	}
	if !ok {
		return store.ErrDenied
	}
	return nil
}

// Secondary lanes run the scheduler and publisher only. Each has a private
// pool, broker connection and retry loop. No barrier waits for a stalled peer.
func startScheduling(ctx context.Context, primary transport.Broker, host schedulerHost) error {
	names, err := extraTenants(os.Getenv("TESSORA_SCHEDULER_TENANTS"), primary.Service.Tenant)
	if err != nil {
		return err
	}
	if len(names) == 0 {
		startSingle(ctx, primary)
		return nil
	}
	if primary.DB.Pack != nil || primary.DB.PackCatalog != nil || primary.StreamReplicas == 3 || host.health == nil || host.credential == nil {
		return store.ErrDenied
	}
	if err = checkBinding(ctx, primary, "scheduler"); err != nil {
		return err
	}
	host.health.slots = make([]laneStatus, len(names)+1)
	main, err := transport.NewTenantScheduler([]transport.Broker{primary})
	if err != nil {
		return err
	}
	go serveLane(ctx, primary, main, "scheduler", &host.health.slots[0], nil)
	for i, name := range names {
		go host.supervise(ctx, name, primary.Service.Namespace, &host.health.slots[i+1])
	}
	return nil
}

func (h schedulerHost) supervise(ctx context.Context, name, ns string, status *laneStatus) {
	delay := time.Second
	for ctx.Err() == nil {
		since := time.Now()
		h.secondary(ctx, name, ns, status)
		if ctx.Err() != nil {
			return
		}
		status.failed()
		if time.Since(since) > time.Minute {
			delay = time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		delay = min(30*time.Second, delay*2)
	}
}

func (h schedulerHost) secondary(ctx context.Context, name, ns string, status *laneStatus) {
	user := "scheduler_" + name
	password, brokerSecret := h.credential(user+".db"), h.credential(user+".broker")
	if password == "" || brokerSecret == "" {
		return
	}
	config, err := pgxpool.ParseConfig("postgres://" + user + "@" + h.postgres + "/postgres?sslmode=disable&target_session_attrs=read-write")
	if err != nil {
		return
	}
	config.ConnConfig.Password = password
	if h.database != "" {
		config.ConnConfig.Database = h.database
	}
	config.MaxConns = 2
	init, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	pool, err := pgxpool.NewWithConfig(init, config)
	if err != nil {
		return
	}
	defer pool.Close()
	b := transport.Broker{DB: store.Store{Pool: pool, ID: rand.Text}, Service: store.Principal{Tenant: name, Namespace: ns, Actor: user}}
	if checkBinding(init, b, user) != nil || b.DB.CheckPack(init, b.Service) != nil {
		return
	}
	nc, err := workload.ConnectBroker(h.broker, nats.UserInfo(user, brokerSecret), nats.CustomInboxPrefix("_INBOX."+user), nats.Timeout(2*time.Second),
		nats.ErrorHandler(func(_ *nats.Conn, _ *nats.Subscription, _ error) { status.failed() }))
	if err != nil {
		return
	}
	defer nc.Close()
	b.JS, err = jetstream.New(nc)
	if err != nil {
		return
	}
	if _, err = b.JS.Stream(init, "WORK"); err != nil {
		return
	}
	scheduler, err := transport.NewTenantScheduler([]transport.Broker{b})
	if err != nil || b.DB.Rebuild(init, b.Service) != nil {
		return
	}
	cancel()
	serveLane(ctx, b, scheduler, user, status, nc)
}

func serveLane(parent context.Context, b transport.Broker, s *transport.TenantScheduler, login string, status *laneStatus, nc *nats.Conn) {
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	go func() { defer close(done); b.DB.MaintainRetries(ctx, b.Service, status.cleaned) }()
	defer func() { cancel(); <-done }()
	var sample time.Time
	for ctx.Err() == nil {
		if nc != nil && nc.IsClosed() {
			return
		}
		if !time.Now().Before(sample) {
			probe, stop := context.WithTimeout(ctx, 2*time.Second)
			err := checkBinding(probe, b, login)
			if err == nil {
				err = b.DB.CheckPack(probe, b.Service)
			}
			if err == nil {
				_, err = b.JS.Stream(probe, "WORK")
			}
			var stats []store.QueueStats
			if err == nil {
				stats, err = b.DB.Backlog(probe, b.Service)
			}
			stop()
			if err != nil {
				status.failed()
				select {
				case <-ctx.Done():
					return
				case <-time.After(time.Second):
				}
				continue
			}
			status.sample(stats)
			sample = time.Now().Add(5 * time.Second)
		}
		turns := s.Round(ctx)
		if len(turns) == 0 {
			return
		}
		turn := turns[0]
		delay := 100 * time.Millisecond
		if turn.Err != nil {
			status.failed()
			delay = time.Second
		} else {
			status.turn.Store(time.Now().UnixNano())
			if turn.Delivery.ID != "" || turn.Sweep.Timers > 0 || turn.Sweep.Expired > 0 {
				continue
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
	}
}

func startSingle(ctx context.Context, b transport.Broker) {
	db, service := b.DB, b.Service
	go db.MaintainRetries(ctx, service, func(_ int, err error) {
		if err != nil {
			log.Print("retry cleanup delayed")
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
			}
			if _, err := db.Drain(ctx, service, 32); err != nil {
				log.Print("workflow sweep failed")
			}
		}
	}()
	dispatcher, err := transport.NewDispatcher([]transport.Partition{{Broker: b, Class: "interactive", Cost: 1, Weight: 1}}, 32)
	if err != nil {
		log.Fatal("dispatcher configuration failed")
	}
	go dispatcher.Run(ctx, func(error) { log.Print("relay failed") })
}
