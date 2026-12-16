package studio

import (
	"fmt"
	"maps"
	"slices"
	"time"
	"unicode/utf8"

	"example.com/tessora/internal/compiler"
	"example.com/tessora/internal/kernel"
)

type MockAction struct {
	Node, Outcome string
	Output        Object
}

// Only the pure reducer is reachable here. A scripted outcome is a simulated
// event and never resolves an actual wait or creates a decision record.
func Simulate(p *compiler.Plan, seed string, clock time.Time, input Object, script []MockAction) (Object, error) {
	counter := 0
	r := kernel.Reducer{Plan: p, Now: clock.UTC(), ID: func() string { counter++; return fmt.Sprintf("mock-%s-%06d", seed, counter) }}
	state, err := r.Start(input)
	if err != nil {
		return nil, err
	}
	for step := 0; step < 1024; step++ {
		if state.Status == "WAITING" && len(script) > 0 {
			a := script[0]
			script = script[1:]
			visit := state.Visits[state.Pending]
			if visit.Node != a.Node {
				return nil, kernel.ErrInput
			}
			out := a.Output
			switch p.Node(a.Node).Kind {
			case "human":
				out = Object{"action": a.Outcome}
			case "wait":
				if a.Outcome == "received" && out["receipt"] == nil {
					return nil, kernel.ErrInput
				}
			}
			state, err = r.Resume(state, state.Pending, a.Outcome, out)
			if err != nil {
				return nil, kernel.ErrInput
			}
			continue
		}
		if state.Status != "RUNNING" {
			if len(script) != 0 {
				return nil, kernel.ErrInput
			}
			return Object{"simulated": true, "status": state.Status, "timeline": state.Events, "effectIntents": []any{}, "costMicroUSD": 0, "clock": r.Now, "seed": seed}, nil
		}
		id := ""
		for _, k := range slices.Sorted(maps.Keys(state.Tasks)) {
			if state.Tasks[k].State == "QUEUED" {
				id = k
				break
			}
		}
		if id == "" {
			return nil, kernel.ErrInput
		}
		task := state.Tasks[id]
		text, ok := state.Visits[task.Visit].Input["text"].(string)
		if !ok {
			return nil, kernel.ErrInput
		}
		var out Object
		switch task.Uses {
		case "text.echo@1.0.0":
			out = Object{"text": text}
		case "text.length@1.0.0":
			out = Object{"length": utf8.RuneCountInString(text)}
		default:
			return nil, kernel.ErrInput
		}
		state, err = r.Success(state, id, out)
		if err != nil {
			return nil, err
		}
	}
	return nil, kernel.ErrInput
}
