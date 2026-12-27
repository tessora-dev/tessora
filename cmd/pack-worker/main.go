// pack-worker runs the trusted gateway. The third-party image gets only JSON.
package main

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"example.com/tessora/internal/packrunner"
	"example.com/tessora/internal/workload"
	sdk "example.com/tessora/sdk/go"
	"example.com/tessora/sdk/go/pack"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if run(ctx, os.Args[1:]) != nil {
		fmt.Fprintln(os.Stderr, "pack gateway unavailable")
		os.Exit(1)
	}
}
func run(ctx context.Context, args []string) error {
	invalid := errors.New("invalid configuration")
	if len(args) == 1 && args[0] == "watch" {
		for ctx.Err() == nil {
			sweep, stop := context.WithTimeout(ctx, 30*time.Second)
			err := packrunner.Reap(sweep)
			stop()
			if err != nil {
				fmt.Fprintln(os.Stderr, "isolated task cleanup incomplete")
			}
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(time.Second):
			}
		}
		return nil
	}
	if len(args) == 1 && args[0] == "reap" {
		c, stop := context.WithTimeout(ctx, 30*time.Second)
		defer stop()
		return packrunner.Reap(c)
	}
	if len(args) != 2 || (args[0] != "inspect" && args[0] != "run") {
		return invalid
	}
	get := os.Getenv
	tenant, ns := get("TESSORA_TENANT"), get("TESSORA_NAMESPACE")
	v, err := pack.LoadRelease(get("TESSORA_PACK_FILE"), get("TESSORA_PACK_RELEASE"), get("TESSORA_PACK_SHA256"), get("TESSORA_PACK_PUBLISHER"), tenant, ns, time.Now())
	if err != nil {
		return err
	}
	_, image, binding, err := v.Binding(args[1])
	if err != nil {
		return err
	}
	pool := "dp_" + binding
	if args[0] == "inspect" {
		fmt.Println("permit", v.Permit().Digest, "publisher", v.Permit().Publisher, "pool", pool, "image", image)
		return nil
	}
	api, broker := get("TESSORA_PACK_API"), get("TESSORA_PACK_BROKER")
	for scheme, endpoint := range map[string]string{"http": api, "nats": broker} {
		u, e := url.Parse(endpoint)
		if e != nil || u.Scheme != scheme || u.Hostname() != "127.0.0.1" || u.Port() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
			return invalid
		}
	}
	raw, err := os.ReadFile(get("TESSORA_PACK_SESSION_FILE"))
	if err != nil || len(raw) == 0 || len(raw) > 4096 {
		return invalid
	}
	token := string(raw)
	nc, err := workload.ConnectBroker(broker, nats.UserInfo(pool, token), nats.CustomInboxPrefix("_INBOX."+pool))
	if err != nil {
		return invalid
	}
	defer nc.Close()
	js, err := jetstream.New(nc)
	if err != nil {
		return err
	}
	w := sdk.Worker{JS: js, Tenant: tenant, Namespace: ns, Session: token, API: api, Capacity: &sdk.Capacity{Free: sdk.Resources{CPUMillis: 500, MemoryMiB: 64, Slots: 1}}}
	probeWorker := w
	active := func(c context.Context) bool {
		return time.Now().Unix() < v.Permit().Expires && probeWorker.ControlReady(c)
	}
	fn, err := packrunner.Handler(v, args[1], active)
	if err != nil {
		return err
	}
	w, err = w.WithReleaseTask(v, args[1], fn)
	if err != nil {
		return err
	}
	return w.RunWhenReady(ctx, active)
}
