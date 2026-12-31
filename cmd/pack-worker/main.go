// pack-worker runs the trusted gateway. The third-party image gets only JSON.
package main

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/signal"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"example.com/tessora/internal/packrunner"
	"example.com/tessora/internal/runtime"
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
	if len(args) >= 1 && (args[0] == "watch" || args[0] == "supervise-watch") {
		if len(args) > 2 || len(args) == 2 && !packrunner.ValidContainer(args[1]) {
			return invalid
		}
		if args[0] == "supervise-watch" {
			return supervise(ctx, args[1:])
		}
		announced := false
		for ctx.Err() == nil {
			sweep, stop := context.WithTimeout(ctx, 30*time.Second)
			var err error
			if len(args) == 2 {
				err = packrunner.ReapOne(sweep, args[1])
			} else {
				err = packrunner.Reap(sweep)
			}
			if err == nil && !announced {
				fmt.Println("watching", os.Getpid())
				announced = true
			}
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
	v, err := pack.LoadAttested(get("TESSORA_PACK_FILE"), get("TESSORA_PACK_RELEASE"), get("TESSORA_PACK_SHA256"), get("TESSORA_PACK_PUBLISHER"), tenant, ns, get("TESSORA_PACK_PROOF"), get("TESSORA_PACK_BUILDER"), time.Now())
	if err != nil {
		return err
	}
	_, image, binding, err := v.Binding(args[1])
	if err != nil {
		return err
	}
	pool := "dp_" + binding
	if args[0] == "inspect" {
		b := v.Provenance()
		if _, requested := os.LookupEnv("TESSORA_PACK_SOURCE"); requested && b.API == "" {
			return invalid
		}
		if b.API != "" {
			f, err := os.Open(get("TESSORA_PACK_SOURCE"))
			if err != nil {
				return invalid
			}
			defer f.Close()
			if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() || !v.VerifySource(f) {
				return invalid
			}
			fmt.Println("developer", b.Developer, "builder", b.Builder, "source", b.SourceSHA256, "release", b.ReleaseSHA256)
		}
		fmt.Println("permit", v.Permit().Digest, "publisher", v.Permit().Publisher, "pool", pool, "image", image)
		return nil
	}
	// The worker reaches the Controller over the broker alone. A deployment
	// that still sets TESSORA_PACK_API is not refused: the value is not read.
	broker := get("TESSORA_PACK_BROKER")
	if u, e := url.Parse(broker); e != nil || u.Scheme != "nats" || u.Hostname() != "127.0.0.1" || u.Port() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return invalid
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
	w := sdk.Worker{JS: js, Tenant: tenant, Namespace: ns, Capacity: &sdk.Capacity{Free: sdk.Resources{CPUMillis: 500, MemoryMiB: 64, Slots: 1}}}
	// The embedded Runtime is ready while it is registered with a
	// Controller that answers. It exists once the task is bound.
	var rt atomic.Pointer[runtime.Runtime]
	active := func(context.Context) bool {
		r := rt.Load()
		return time.Now().Unix() < v.Permit().Expires && r != nil && r.Ready() && r.State() != "unreachable"
	}
	fn, err := packrunner.Handler(v, args[1], active)
	if err != nil {
		return err
	}
	w, err = w.WithReleaseTask(v, args[1], fn)
	if err != nil {
		return err
	}
	embedded, err := w.NewRuntime()
	if err != nil {
		return err
	}
	rt.Store(embedded)
	permitted := func(context.Context) bool { return time.Now().Unix() < v.Permit().Expires }
	return w.RunOn(ctx, embedded, permitted)
}
