package sdk

import (
	"context"
	"example.com/tessora/sdk/go/pack"
	"sync"
	"testing"
)

func TestT11(t *testing.T) {
	capacity := Capacity{Free: Resources{7000, 512, 4}}
	release, ok := capacity.Reserve(Resources{5500, 32, 1})
	if !ok {
		t.Fatal("initial reservation")
	}
	if _, ok = capacity.Reserve(Resources{2000, 32, 1}); ok {
		t.Fatal("overcommit")
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() { defer wg.Done(); release() }()
	}
	wg.Wait()
	if capacity.Free != (Resources{7000, 512, 4}) {
		t.Fatal(capacity.Free)
	}
	if _, ok = capacity.Reserve(Resources{2000, 32, 1}); !ok {
		t.Fatal("leaked capacity")
	}
}

func TestText(t *testing.T) {
	const s = "é👩‍💻e\u0301"
	if Echo(s)["text"] != s || Length(s)["length"] != 6 {
		t.Fatal("Unicode changed")
	}
}

func TestPackHandlerFailure(t *testing.T) {
	task := pack.Task{Uses: "equipment.inspect@1.0.0", Effect: "pure", Inputs: pack.Ports{"fault": "boolean"}, Outputs: pack.Ports{"stop": "boolean"}}
	for _, mode := range []string{"panic", "cancel", "ok"} {
		ctx, cancel := context.WithCancel(t.Context())
		w, err := (Worker{}).WithTask(task, func(_ context.Context, in Object) (Object, error) {
			switch mode {
			case "panic":
				panic("local")
			case "cancel":
				cancel()
			}
			return Object{"stop": in["fault"]}, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		got := w.invoke(ctx, Object{"fault": true})
		cancel()
		if mode == "ok" && got["stop"] != true || mode != "ok" && got != nil {
			t.Fatal(mode, got)
		}
	}
}
