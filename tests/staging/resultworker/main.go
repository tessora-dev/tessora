// Command resultworker pauses SDK result publication in disposable staging pods.
// No task data or worker credential leaves the pod via the test controls.
package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"example.com/tessora/internal/workload"
	sdk "example.com/tessora/sdk/go"
)

const endpoint = "http://127.0.0.1:9091/release"

type gated struct {
	jetstream.JetStream
	release chan struct{}
}

func (g *gated) PublishMsg(ctx context.Context, m *nats.Msg, opts ...jetstream.PublishOpt) (*jetstream.PubAck, error) {
	var f struct {
		ID, ExecutionID, AttemptID, Kind string
		Epoch                            int
	}
	if json.Unmarshal(m.Data, &f) != nil || f.Kind != "result" || f.ID == "" || f.ID != f.AttemptID {
		log.Fatal("unexpected SDK result")
	}
	// Replacement attempts must follow the ordinary SDK path.
	if f.Epoch != 1 {
		return g.JetStream.PublishMsg(ctx, m, opts...)
	}
	fmt.Printf("held %s %s %x\n", f.ExecutionID, f.ID, sha256.Sum256(m.Data))
	select {
	case <-g.release:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	call, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	ack, err := g.JetStream.PublishMsg(call, m, append(opts, jetstream.WithRetryAttempts(0))...)
	if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
		fmt.Println("unconfirmed", f.ID)
	} else {
		fmt.Println("unexpected publish outcome", f.ID)
	}
	return ack, err
}

func main() {
	if len(os.Args) == 2 {
		if os.Args[1] == "release" {
			client := http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{}}
			res, err := client.Post(endpoint, "text/plain", nil)
			if err != nil || res.StatusCode != 204 {
				os.Exit(1)
			}
			res.Body.Close()
			return
		}
		if workload.Probe(os.Args[1]) {
			return
		}
		os.Exit(1)
	}
	if len(os.Args) != 3 || os.Args[1] != "staging" || (os.Args[2] != "echo" && os.Args[2] != "length") {
		os.Exit(2)
	}
	pool := os.Args[2]
	scope, err := workload.FromEnv()
	if err != nil {
		log.Fatal("cell scope missing")
	}
	cfg, err := scope.Identity("worker-" + pool)
	if err != nil {
		log.Fatal("identity rejected")
	}
	nc, err := workload.Connect(cfg)
	if err != nil {
		log.Fatal("broker unavailable")
	}
	defer nc.Close()
	js, err := jetstream.New(nc)
	if err != nil {
		log.Fatal("JetStream unavailable")
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	gate := &gated{js, make(chan struct{})}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /release", func(w http.ResponseWriter, _ *http.Request) {
		select {
		case gate.release <- struct{}{}:
			w.WriteHeader(204)
		default:
			w.WriteHeader(409)
		}
	})
	go func() {
		log.Fatal((&http.Server{Addr: "127.0.0.1:9091", Handler: mux, ReadHeaderTimeout: 2 * time.Second}).ListenAndServe())
	}()
	go func() {
		log.Fatal(workload.Probes(ctx, cfg, func(context.Context) bool { return nc.IsConnected() && nc.ConnectedServerName() == "js-0" }))
	}()
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: cfg.Clone()}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	worker := sdk.Worker{Client: client, JS: gate, Tenant: scope.Tenant, Namespace: scope.Namespace, Pool: pool, API: workload.API, Capacity: &sdk.Capacity{Free: sdk.Resources{CPUMillis: 100, MemoryMiB: 64, Slots: 1}}}
	if worker.Run(ctx) != nil && ctx.Err() == nil {
		log.Fatal("worker stopped")
	}
}
