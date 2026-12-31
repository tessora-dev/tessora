// Package cell runs an SDK worker inside one deployed Tessora cell. The
// worker authenticates with the pod's certificate. It holds no database
// credential and no session token.
package cell

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/nats-io/nats.go/jetstream"

	"example.com/tessora/internal/telemetry"
	"example.com/tessora/internal/workload"
	sdk "example.com/tessora/sdk/go"
)

// Serve runs until the context ends or the certificate nears expiry. The
// tenant and namespace come from the deployment's configuration. bind
// selects the pool: a built-in pool by name, or one task of the configured
// Pack through WithTask or WithReleaseTask. The certificate must name the
// role worker- followed by that pool.
func Serve(parent context.Context, bind func(sdk.Worker) (sdk.Worker, error)) error {
	scope, err := workload.FromEnv()
	if err != nil {
		return err
	}
	w, err := bind(sdk.Worker{Tenant: scope.Tenant, Namespace: scope.Namespace})
	if err != nil {
		return err
	}
	if w.Tenant != scope.Tenant || w.Namespace != scope.Namespace || w.Pool == "" {
		return errors.New("invalid worker binding")
	}
	pool, role := w.Pool, "worker-"+w.Pool
	cfg, err := scope.Identity(role)
	if err != nil {
		return err
	}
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
		if _, e := js.Consumer(c, "WORK", "work-"+scope.Tenant+"-"+pool); e != nil {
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
	go func() { failed <- workload.Serve(ctx, cfg, ":9443", scope.Metrics(q)) }()
	w.Client, w.JS, w.API = client, js, workload.API
	if w.Capacity == nil {
		w.Capacity = &sdk.Capacity{Free: sdk.Resources{CPUMillis: 100, MemoryMiB: 64, Slots: 1}}
	}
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
