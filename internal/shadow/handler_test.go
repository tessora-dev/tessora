package shadow

import (
	"context"
	"os"
	"os/exec"
	"testing"
	"time"

	sdk "example.com/tessora/sdk/go/native"
)

func handlers(t *testing.T, x *Execution, vs, work []obj) []obj {
	t.Helper()
	dir, e := os.MkdirTemp("/tmp", "local-")
	check(t, e)
	t.Cleanup(func() { os.RemoveAll(dir) })
	build := exec.Command("go", "build", "-o", dir+"/count", "../../examples/localcount")
	if b, e := build.CombinedOutput(); e != nil {
		t.Fatalf("%v %s", e, b)
	}
	var results []obj
	for _, profile := range []string{"grpc_v1", "http_v1"} {
		path := dir + "/" + profile
		cmd := exec.Command(dir+"/count", profile, path)
		cmd.Env = []string{}
		cmd.Stderr = os.Stderr
		check(t, cmd.Start())
		t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
		for range 200 {
			if _, e = os.Stat(path); e == nil {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
		l, e := sdk.Open(ctx, x.Contracts, profile, path, "handler")
		check(t, e)
		rt := sdk.New(x.Session, sdk.Resources{Slots: 2, CPU: 500, MemoryMiB: 256})
		leases := make([]sdk.Lease, 2)
		for i, v := range vs {
			leases[i] = sdk.Lease{Task: work[i]["task"].(string), Invocation: v["invocation"].(string), Epoch: 1, Session: x.Session, Until: x.Now.Add(time.Minute), Cost: sdk.Resources{CPU: 250, MemoryMiB: 128, Slots: 1}}
			check(t, rt.Reserve(leases[i], x.Now))
		}
		third := leases[0]
		third.Task = "extra"
		third.Invocation = "extra"
		if rt.Reserve(third, x.Now) == nil {
			t.Fatal("overbook")
		}
		type reply struct {
			index int
			out   obj
			err   error
		}
		replies := make(chan reply, 2)
		for i, v := range vs {
			go func() {
				out, e := rt.Run(ctx, l, leases[i], v, func() time.Time { return x.Now }, nil)
				replies <- reply{i, out, e}
			}()
		}
		previous := results
		results = make([]obj, 2)
		for range vs {
			r := <-replies
			check(t, r.err)
			if r.out["state"] != "SUCCEEDED" {
				t.Fatal("failed pair")
			}
			results[r.index] = r.out
			check(t, rt.Release(leases[r.index]))
		}
		if previous != nil && hash(previous) != hash(results) {
			t.Fatal("protocol disagreement")
		}
		v := decode(jsonBytes(vs[0]))
		v["input"] = obj{"text": "changed"}
		if _, e = l.Execute(ctx, "invoke", v); e == nil {
			t.Fatal("changed input executed")
		}
		v["invocation"] = "extra"
		if _, e = l.Execute(ctx, "inspect", v); e == nil {
			t.Fatal("unknown invocation")
		}
		check(t, rt.Reserve(third, x.Now))
		stop := make(chan struct{})
		close(stop)
		r, e := rt.Run(ctx, l, third, v, func() time.Time { return x.Now }, stop)
		check(t, e)
		if r["state"] != "CANCELLED" {
			t.Fatal("cancel")
		}
		check(t, rt.Release(third))
		l.Close()
		cancel()
		t.Log("C422", profile, "two live keys, third refused, conflict and cancellation verified, empty handler environment")
	}
	return results
}
