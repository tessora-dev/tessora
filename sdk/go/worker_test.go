package sdk

import (
	"context"
	"errors"
	"example.com/tessora/sdk/go/pack"
	"fmt"
	"runtime"
	"sync"
	"testing"
	"time"

	worker "example.com/tessora/internal/runtime"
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
	for _, mode := range []string{"panic", "exit", "error", "retryable", "retryable-cancel", "nil", "cancel", "ok"} {
		ctx, cancel := context.WithCancel(t.Context())
		w, err := (Worker{}).WithTask(task, func(_ context.Context, in Object) (Object, error) {
			switch mode {
			case "panic":
				panic("local")
			case "exit":
				runtime.Goexit()
			case "error":
				return Object{"stop": true}, errors.New("do not trust this output")
			case "retryable":
				return Object{"stop": true}, fmt.Errorf("inspection: %w", Retryable(errors.New("sensor timed out")))
			case "retryable-cancel":
				cancel()
				return nil, Retryable(errors.New("stopped"))
			case "nil":
				return nil, nil
			case "cancel":
				cancel()
			}
			return Object{"stop": in["fault"]}, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan execution, 1)
		go w.invoke(ctx, Object{"fault": true}, done)
		result := <-done
		status, got := result.payload(w.catalog.Providers[task.Uses])
		cancel()
		if mode == "ok" && (status != "success" || got["stop"] != true) || mode != "ok" && (status != "failure" || got == nil || len(got) != 0) {
			t.Fatal(mode, got)
		}
		// Only the handler's own marked error is retryable, and only while
		// the task was not stopped: a panic or a refused output would not
		// pass on another try.
		if result.retry != (mode == "retryable") {
			t.Fatal(mode, " retryable: ", result.retry)
		}
	}
}

// Work item 12. A worker with three slots has three tasks in hand at once
// and never a fourth, and it finishes them before it returns.
func TestWorkerSlots(t *testing.T) {
	const slots, tasks = 3, 7
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var mu sync.Mutex
	handed, busy, most, finished := 0, 0, 0, 0
	full, free := make(chan struct{}), make(chan struct{})
	next := func(c context.Context, _ time.Duration) (*worker.Task, string) {
		mu.Lock()
		defer mu.Unlock()
		if handed == tasks {
			// The last task is out. The worker is told to stop while
			// tasks are still in hand.
			cancel()
			return nil, "active"
		}
		handed++
		return &worker.Task{ID: fmt.Sprint(handed)}, "active"
	}
	handle := func(*worker.Task) {
		mu.Lock()
		busy++
		most = max(most, busy)
		if busy == slots {
			select {
			case <-full:
			default:
				close(full)
			}
		}
		mu.Unlock()
		// No task ends before every slot was busy at once.
		<-free
		mu.Lock()
		busy--
		finished++
		mu.Unlock()
	}
	w := Worker{Slots: slots, Capacity: CapacityFor(slots)}
	done := make(chan error, 1)
	go func() {
		select {
		case <-full:
		case <-time.After(10 * time.Second):
		}
		close(free)
	}()
	if err := w.serve(ctx, done, nil, next, handle); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if most != slots || finished != tasks || busy != 0 {
		t.Fatalf("at most %d tasks at once and %d finished, want %d and %d", most, finished, slots, tasks)
	}
	if w.Capacity.Free != (Resources{taskResources.CPUMillis * slots, taskResources.MemoryMiB * slots, slots}) {
		t.Fatal("leaked capacity", w.Capacity.Free)
	}
	// One slot is the default, as before.
	if (Worker{}).slots() != 1 {
		t.Fatal("default slots")
	}
	for raw, want := range map[string]int{"": 1, "1": 1, "8": 8, "64": 64} {
		if got, err := SlotsFrom(raw); err != nil || got != want {
			t.Fatal(raw, got, err)
		}
	}
	for _, raw := range []string{"0", "-1", "65", "two", "2.0", " 2", "+2", "02"} {
		if got, err := SlotsFrom(raw); err == nil {
			t.Fatal("accepted", raw, got)
		}
	}
}
