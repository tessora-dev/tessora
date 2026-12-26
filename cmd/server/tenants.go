package main

import (
	"context"
	"crypto/rand"
	"errors"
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
	postgres, broker string
	credential       func(string) string
}

// Secondary lanes run only the scheduler and publisher. A lane must
// already have a reader-compatible database and provisioned streams.
// Workers, result consumers and identity gateways stay tenant-specific.
func startScheduling(ctx context.Context, primary transport.Broker, host schedulerHost) error {
	names, err := extraTenants(os.Getenv("TESSORA_SCHEDULER_TENANTS"), primary.Service.Tenant)
	if err != nil {
		return err
	}
	if len(names) == 0 {
		startSingle(ctx, primary)
		return nil
	}
	if primary.DB.Pack != nil || primary.DB.PackCatalog != nil || primary.StreamReplicas == 3 {
		return store.ErrDenied
	}
	brokers := []transport.Broker{primary}
	var closers []func()
	var running bool
	defer func() {
		if !running {
			for _, closeLane := range closers {
				closeLane()
			}
		}
	}()
	for _, name := range names {
		user := "scheduler_" + name
		config, e := pgxpool.ParseConfig("postgres://" + user + "@" + host.postgres + "/postgres?sslmode=disable&target_session_attrs=read-write")
		if e != nil {
			return e
		}
		config.ConnConfig.Password = host.credential(user + ".db")
		config.MaxConns = 2
		pool, e := pgxpool.NewWithConfig(ctx, config)
		if e != nil {
			return e
		}
		closers = append(closers, pool.Close)
		nc, e := workload.ConnectBroker(host.broker, nats.UserInfo(user, host.credential(user+".broker")))
		if e != nil {
			return e
		}
		closers = append(closers, nc.Close)
		js, e := jetstream.New(nc)
		if e != nil {
			return e
		}
		lane := transport.Broker{DB: store.Store{Pool: pool, ID: rand.Text}, JS: js, Service: store.Principal{Tenant: name, Namespace: primary.Service.Namespace, Actor: user}}
		if e = lane.DB.CheckPack(ctx, lane.Service); e != nil {
			return e
		}
		if e = lane.DB.Rebuild(ctx, lane.Service); e != nil {
			return e
		}
		brokers = append(brokers, lane)
	}
	scheduler, err := transport.NewTenantScheduler(brokers)
	if err != nil {
		return err
	}
	running = true
	go func() {
		defer func() {
			for _, closeLane := range closers {
				closeLane()
			}
		}()
		runTenants(ctx, scheduler)
	}()
	return nil
}

func runTenants(ctx context.Context, scheduler *transport.TenantScheduler) {
	nextReport := time.Time{}
	for ctx.Err() == nil {
		busy := false
		for _, turn := range scheduler.Round(ctx) {
			if turn.Err != nil && !errors.Is(turn.Err, context.Canceled) && time.Now().After(nextReport) {
				log.Print("tenant scheduling delayed")
				nextReport = time.Now().Add(time.Second)
			}
			busy = busy || turn.Delivery.ID != "" || turn.Sweep.Timers > 0 || turn.Sweep.Expired > 0
		}
		if !busy {
			select {
			case <-ctx.Done():
				return
			case <-time.After(100 * time.Millisecond):
			}
		}
	}
}

func startSingle(ctx context.Context, b transport.Broker) {
	db, service := b.DB, b.Service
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
