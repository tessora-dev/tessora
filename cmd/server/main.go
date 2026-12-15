// Command server runs a single loopback-only scheduler for the synthetic lab.
package main

import (
	"context"
	"crypto/rand"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"example.com/tessora/internal/registry"
	"example.com/tessora/internal/store"
	"example.com/tessora/internal/transport"
)

func secret(name string) string {
	b, err := os.ReadFile("/server/" + name)
	if err != nil || len(b) == 0 {
		log.Fatal("missing development credential")
	}
	return string(b)
}

func main() {
	if len(os.Args) == 2 && os.Args[1] == "init" {
		provision()
		return
	}
	ctx := context.Background()
	if _, err := registry.Development(); err != nil {
		log.Fatal("catalog verification failed")
	}
	pool, err := pgxpool.New(ctx, "postgres://scheduler:"+secret("db")+"@postgres/postgres?sslmode=disable")
	if err != nil || pool.Ping(ctx) != nil {
		log.Fatal("database unavailable")
	}
	defer pool.Close()
	db := store.Store{Pool: pool, ID: rand.Text}
	nc, err := nats.Connect(nats.DefaultURL, nats.UserInfo("scheduler", secret("broker")))
	if err != nil {
		log.Fatal("broker unavailable")
	}
	defer nc.Close()
	js, err := jetstream.New(nc)
	if err != nil {
		log.Fatal("JetStream unavailable")
	}
	service := store.Principal{Tenant: "acme", Namespace: "lab", Actor: "scheduler-" + rand.Text()}
	b := transport.Broker{RedeliverEcho: os.Getenv("M1_FAILURES") == "1", JS: js, DB: db, Service: service, Workers: map[string]store.Principal{}}
	sessions := map[string]store.Principal{secret("user"): {Tenant: "acme", Namespace: "lab", Actor: "lab-user"}}
	for _, name := range []string{"echo", "length"} {
		p := store.Principal{Tenant: "acme", Namespace: "lab", Actor: "worker-" + name, Pool: name}
		sessions[secret(name)] = p
		b.Workers[name] = p
	}
	c, err := b.Setup(ctx)
	if err != nil {
		log.Fatal("stream setup failed")
	}
	consumer, err := c.Consume(func(msg jetstream.Msg) {
		if err := b.Receive(ctx, msg); err != nil {
			log.Print("result acknowledgement failed")
		} else if meta, err := msg.Metadata(); err == nil && meta.NumDelivered > 1 {
			log.Printf("result redelivery handled, delivery %d", meta.NumDelivered)
		}
	})
	if err != nil {
		log.Fatal("consumer unavailable")
	}
	defer consumer.Stop()
	go func() {
		tick := time.NewTicker(250 * time.Millisecond)
		defer tick.Stop()
		for range tick.C {
			if err := db.Expire(ctx, service); err != nil {
				log.Print("lease sweep failed")
			}
			if err := b.Relay(ctx, nil); err != nil {
				log.Print("relay failed")
			}
		}
	}()
	port := os.Getenv("PORT")
	if port != "8081" {
		port = "8080"
	}
	server := http.Server{Addr: "127.0.0.1:" + port, Handler: transport.Handler(db, sessions), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 30 * time.Second}
	log.Printf("lab scheduler listening on %s", server.Addr)
	log.Fatal(server.ListenAndServe())
}
