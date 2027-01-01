package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"example.com/tessora/internal/telemetry"
	"example.com/tessora/internal/workload"
	sdk "example.com/tessora/sdk/go"
)

func main() {
	if len(os.Args) > 1 {
		if len(os.Args) == 2 && workload.Probe(os.Args[1]) {
			return
		}
		if len(os.Args) != 3 || os.Args[1] != "staging" {
			os.Exit(2)
		}
		if staging(os.Args[2]) != nil {
			log.Fatal("staging worker unavailable")
		}
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	_, tp, err := telemetry.Install(ctx, "worker", 256)
	if err != nil {
		log.Fatal("telemetry initialization failed")
	}
	defer tp.Shutdown(context.Background())
	pool := os.Getenv("POOL")
	token, err := os.ReadFile("/worker/session")
	if err != nil || len(token) == 0 {
		log.Fatal("missing session")
	}
	nc, err := workload.ConnectBroker(nats.DefaultURL, nats.UserInfo(pool, string(token)), nats.CustomInboxPrefix("_INBOX."+pool))
	if err != nil {
		log.Fatal("broker unavailable")
	}
	defer nc.Close()
	js, err := jetstream.New(nc)
	if err != nil {
		log.Fatal("JetStream unavailable")
	}
	fault := os.Getenv("M1_FAILURES") == "1"
	slots, err := sdk.SlotsFrom(os.Getenv("TESSORA_WORKER_SLOTS"))
	if err != nil {
		log.Fatal("invalid worker slots")
	}
	w := sdk.Worker{JS: js, Pool: pool, Tenant: "acme", Namespace: "lab", Slots: slots,
		Capacity:  sdk.CapacityFor(slots),
		DropFirst: fault && pool == "length", Duplicate: fault && pool == "echo"}
	// The embedded Runtime pulls only while the Controller answers it.
	if err := w.Run(ctx); err != nil && ctx.Err() == nil {
		log.Fatal("worker unavailable")
	}
}
