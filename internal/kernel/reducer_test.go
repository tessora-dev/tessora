package kernel

import (
	"fmt"
	"os"
	"reflect"
	"testing"
	"time"

	"example.com/tessora/internal/compiler"
)

func fixture(t *testing.T) (Reducer, State) {
	src, err := os.ReadFile("../../examples/fork.yaml")
	if err != nil {
		t.Fatal(err)
	}
	p, err := compiler.Compile(src)
	if err != nil {
		t.Fatal(err)
	}
	i := 0
	r := Reducer{p, time.Unix(1, 0).UTC(), func() string { i++; return fmt.Sprint(i) }}
	s, err := r.Start(Object{"text": "hello"})
	if err != nil {
		t.Fatal(err)
	}
	return r, s
}

func TestT03T04(t *testing.T) {
	for _, order := range [][]string{{"echo", "count"}, {"count", "echo"}} {
		r, start := fixture(t)
		outputs := map[string]Object{"count": {"length": float64(5)}, "echo": {"text": "hello"}}
		tasks := map[string]string{}
		for id, task := range start.Tasks {
			tasks[task.Node] = id
		}
		s := start
		for i, node := range order {
			var err error
			s, err = r.Success(s, tasks[node], outputs[node])
			if err != nil {
				t.Fatal(err)
			}
			for range 2 {
				dup, err := r.Success(s, tasks[node], outputs[node])
				if err != nil || !reflect.DeepEqual(s, dup) {
					t.Fatal("duplicate advanced", err)
				}
			}
			if i == 0 && (s.Status != "RUNNING" || len(s.Arrivals) != 1 || len(s.Visits) != 3) {
				t.Fatal(s)
			}
		}
		if len(start.Arrivals) != 0 || len(start.Outputs) != 0 {
			t.Fatal("mutated initial state")
		}
		if s.Status != "COMPLETED" || len(s.Visits) != 5 || len(s.Tokens) != 6 || len(s.Arrivals) != 2 || !reflect.DeepEqual(s.Summary, Object{"text": "hello", "length": float64(5)}) {
			t.Fatal(s)
		}
		counts := map[string]int{}
		for _, e := range s.Events {
			counts[e.Type]++
		}
		if counts["JOIN_RELEASED"] != 1 || counts["RUN_COMPLETED"] != 1 {
			t.Fatal(counts)
		}
	}
}
func TestInvalidOutputFencesSiblings(t *testing.T) {
	r, s := fixture(t)
	for id := range s.Tasks {
		failed, err := r.Success(s, id, Object{"bad": true})
		if err != nil || failed.Status != "INCIDENT" || len(failed.Outputs) != 0 {
			t.Fatal(failed, err)
		}
		for other := range s.Tasks {
			if _, err := r.Success(failed, other, Object{"text": "hello"}); err == nil {
				t.Fatal("late success")
			}
		}
	}
}
