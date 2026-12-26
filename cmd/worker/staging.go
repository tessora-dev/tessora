package main

import (
	"context"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/nats-io/nats.go/jetstream"

	"example.com/tessora/internal/telemetry"
	"example.com/tessora/internal/workload"
	sdk "example.com/tessora/sdk/go"
)

func staging(pool string) error {
	if pool != "echo" && pool != "length" {
		return workload.ErrIdentity
	}
	role := "worker-" + pool
	cfg, err := workload.Identity(role)
	if err != nil {
		return err
	}
	parent, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithDeadline(parent, cfg.Certificates[0].Leaf.NotAfter.Add(-time.Minute))
	defer cancel()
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
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: cfg.Clone()}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer client.CloseIdleConnections()
	ready := func(c context.Context) bool {
		if !nc.IsConnected() {
			return false
		}
		if _, e := js.Consumer(c, "WORK", "work-"+workload.Tenant+"-"+pool); e != nil {
			return false
		}
		req, e := http.NewRequestWithContext(c, "GET", workload.API+"/worker-ready", nil)
		if e != nil {
			return false
		}
		res, e := client.Do(req)
		if e != nil {
			return false
		}
		defer res.Body.Close()
		return res.StatusCode == 200
	}
	failed := make(chan error, 2)
	go func() { failed <- workload.Probes(ctx, cfg, ready) }()
	go func() { failed <- workload.Serve(ctx, cfg, ":9443", workload.Metrics(q)) }()
	w := sdk.Worker{Client: client, JS: js, Tenant: workload.Tenant, Namespace: workload.Namespace, Pool: pool, API: workload.API, Capacity: &sdk.Capacity{Free: sdk.Resources{CPUMillis: 100, MemoryMiB: 64, Slots: 1}}}
	for ctx.Err() == nil {
		c, done := context.WithTimeout(ctx, 2*time.Second)
		ok := ready(c)
		done()
		if ok {
			if err = w.RunWhenReady(ctx, ready); err != nil && ctx.Err() == nil {
				return err
			}
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case e := <-failed:
			return e
		case <-time.After(2 * time.Second):
		}
	}
	return nil
}
