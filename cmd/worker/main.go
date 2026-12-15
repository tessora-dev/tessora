package main

import (
	"context"
	"log"
	"os"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	sdk "example.com/tessora/sdk/go"
)

func main() {
	pool := os.Getenv("POOL")
	token, err := os.ReadFile("/worker/session")
	if err != nil || len(token) == 0 {
		log.Fatal("missing session")
	}
	nc, err := nats.Connect(nats.DefaultURL, nats.UserInfo(pool, string(token)), nats.CustomInboxPrefix("_INBOX."+pool))
	if err != nil {
		log.Fatal("broker unavailable")
	}
	defer nc.Close()
	js, err := jetstream.New(nc)
	if err != nil {
		log.Fatal("JetStream unavailable")
	}
	fault := os.Getenv("M1_FAILURES") == "1"
	w := sdk.Worker{JS: js, Pool: pool, Tenant: "acme", Namespace: "lab", Session: string(token), API: "http://127.0.0.1:8080",
		Capacity:  &sdk.Capacity{Free: sdk.Resources{CPUMillis: 1000, MemoryMiB: 128, Slots: 1}},
		DropFirst: fault && pool == "length", Duplicate: fault && pool == "echo"}
	if err := w.Run(context.Background()); err != nil {
		log.Fatal("worker unavailable")
	}
}
