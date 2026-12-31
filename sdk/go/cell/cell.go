// Package cell runs an SDK worker inside one deployed Tessora cell. The
// worker authenticates with the pod's certificate. It holds no database
// credential and no session token.
package cell

import (
	"context"
	"errors"
	"net/http"
	"os"
	"time"

	"github.com/nats-io/nats.go/jetstream"

	"example.com/tessora/internal/runtime"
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
	w.Client, w.JS, w.API = client, js, workload.API
	if w.Capacity == nil {
		w.Capacity = &sdk.Capacity{Free: sdk.Resources{CPUMillis: 100, MemoryMiB: 64, Slots: 1}}
	}
	if w.Instance == "" {
		// The pod name, so that an operator can pause or drain this pod.
		host, _ := os.Hostname()
		w.Instance = runtime.InstanceName(host)
	}
	rt, err := w.NewRuntime()
	if err != nil {
		return err
	}
	// Ready while the Runtime is registered with a Controller that answers
	// over NATS. Nothing here calls the Controller over HTTP.
	ready := func(c context.Context) bool {
		if !nc.IsConnected() {
			return false
		}
		if _, e := js.Consumer(c, "WORK", "work-"+scope.Tenant+"-"+pool); e != nil {
			return false
		}
		return rt.Serving()
	}
	failed := make(chan error, 3)
	go func() { failed <- workload.Probes(ctx, cfg, ready) }()
	go func() { failed <- workload.Serve(ctx, cfg, ":9443", scope.Metrics(q)) }()
	for ctx.Err() == nil {
		// The work consumer exists once the dispatcher has started.
		c, done := context.WithTimeout(ctx, 2*time.Second)
		_, err = js.Consumer(c, "WORK", "work-"+scope.Tenant+"-"+pool)
		done()
		if err == nil {
			if err = w.RunOn(ctx, rt, nil); err != nil && ctx.Err() == nil {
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
