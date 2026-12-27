// Build this example in a separate module. It imports only the public SDK.
package main

import (
	"context"
	"fmt"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"os"

	sdk "example.com/tessora/sdk/go"
	"example.com/tessora/sdk/go/pack"
)

func main() {
	t := pack.Task{Uses: "inspection.check@1.0.0", Effect: "pure", Inputs: pack.Ports{"asset": "string", "defect": "boolean"}, Outputs: pack.Ports{"hold": "boolean", "asset": "string"}}
	edition := func(v string, tasks []pack.Task) pack.Edition {
		return pack.Edition{Identity: pack.Identity{ID: "inspection", Version: v, Title: "Equipment inspection"}, Tasks: tasks}
	}
	next := t
	next.Uses = "inspection.check@1.1.0"
	bundle := pack.Bundle{API: pack.Version, Editions: []pack.Edition{edition("1.0.0", []pack.Task{t}), edition("1.1.0", []pack.Task{t, next}), edition("2.0.0", []pack.Task{})}}
	data, err := bundle.Encode()
	must(err)
	if len(os.Args) == 1 {
		_, err = os.Stdout.Write(data)
		must(err)
		return
	}
	if len(os.Args) != 2 {
		os.Exit(2)
	}
	switch os.Args[1] {
	case "pool":
		fmt.Println(t.Pool())
		return
	case "worker":
	case "worker-v11":
		t = next
	default:
		os.Exit(2)
	}
	token := os.Getenv("SESSION")
	if token == "" {
		os.Exit(2)
	}
	nc, err := nats.Connect(os.Getenv("BROKER"), nats.UserInfo(t.Pool(), token), nats.CustomInboxPrefix("_INBOX."+t.Pool()))
	must(err)
	defer nc.Close()
	js, err := jetstream.New(nc)
	must(err)
	w := sdk.Worker{JS: js, API: os.Getenv("API"), Tenant: os.Getenv("TENANT"), Namespace: os.Getenv("NAMESPACE"), Session: token, Capacity: &sdk.Capacity{Free: sdk.Resources{CPUMillis: 50, MemoryMiB: 32, Slots: 1}}}
	w, err = w.WithTask(t, func(ctx context.Context, in sdk.Object) (sdk.Object, error) {
		return sdk.Object{"asset": in["asset"], "hold": in["defect"]}, nil
	})
	must(err)
	must(w.Run(context.Background()))
}
func must(e error) {
	if e != nil {
		fmt.Fprintln(os.Stderr, "inspection worker unavailable")
		os.Exit(1)
	}
}
