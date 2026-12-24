package compiler_test

import (
	"strconv"
	"strings"
	"testing"

	"example.com/tessora/internal/compiler"
	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/registry"
)

const weather = `apiVersion: wf/v1
kind: Workflow
name: weather
version: v1
namespace: observatory
start: forecast
nodes:
- {id: forecast, kind: decision, uses: sky.check@1, bind: {rain: $input.wet}, edges: {clear: done, storm: alert}}
- {id: done, kind: end, outcome: COMPLETED, bind: {sky: $nodes.forecast.output.sky}, edges: {}}
- {id: alert, kind: wait, correlate: station, deadline: PT1H, bind: {station: $input.sensor}, edges: {received: verify, timeout: done}}
- {id: verify, kind: human, assign: forecaster, bind: {signal: $nodes.alert.output.signal}, edges: {record: done}}
`

func TestApplicationIsolation(t *testing.T) {
	digest, err := registry.Digest("sky-v1")
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	d := compiler.Decision{
		Contract: compiler.Contract{Inputs: compiler.Ports{"rain": "boolean"}, Outputs: compiler.Ports{"sky": "string"}, Outcomes: []string{"storm", "clear"}},
		Lock:     func() (string, error) { return digest, nil },
		Evaluate: func(in map[string]any) (string, map[string]any, error) {
			calls++
			sky := "clear"
			if in["rain"].(bool) {
				sky = "storm"
			}
			return sky, map[string]any{"sky": sky}, nil
		},
	}
	profile := compiler.Profile{
		Inputs:       compiler.Ports{"wet": "boolean", "sensor": "string"},
		Decisions:    map[string]compiler.Decision{"sky.check@1": d, "sky.unused@1": d},
		Assignments:  map[string]compiler.Contract{"forecaster": {Inputs: compiler.Ports{"signal": "string"}, Outcomes: []string{"record"}}},
		Correlations: map[string]compiler.Contract{"station": {Inputs: compiler.Ports{"station": "string"}, Outputs: compiler.Ports{"signal": "string"}, Outcomes: []string{"received", "timeout"}}},
	}
	if _, err := compiler.Compile([]byte(weather)); err == nil {
		t.Fatal("implicit application")
	}
	p, err := compiler.CompileWithProfile([]byte(weather), profile)
	if err != nil {
		t.Fatal(err)
	}
	q, err := compiler.CompileWithProfile(p.Graph(), profile)
	if err != nil || q.Digest() != p.Digest() || q.LockDigest() != p.LockDigest() {
		t.Fatal("reload", err)
	}
	for _, tc := range [][2]string{{"sky.check", "sky.absent"}, {"kind: decision", "kind: agent"}, {"$input.wet", "$input.sensor"}, {"$input.wet", "$input.missing"}, {"$input.wet", "yes"}, {"output.signal", "output.missing"}, {"forecaster", "intruder"}, {"correlate: station", "correlate: other"}, {"storm: alert", "rain: alert"}, {"output.sky", "output.signal"}} {
		if _, err := compiler.CompileWithProfile([]byte(strings.Replace(weather, tc[0], tc[1], 1)), profile); err == nil {
			t.Fatal("accepted", tc)
		}
	}
	delete(profile.Decisions, "sky.check@1")
	d.Inputs["rain"] = "string"
	d.Outcomes[0] = "other"
	sequence := 0
	r := kernel.Reducer{Plan: q, ID: func() string { sequence++; return strconv.Itoa(sequence) }}
	if _, err := r.Start(kernel.Object{"wet": "true", "sensor": "north"}); err != kernel.ErrInput {
		t.Fatal(err)
	}
	for _, wet := range []bool{true, false} {
		state, err := r.Start(kernel.Object{"wet": wet, "sensor": "north"})
		if err != nil || wet && (state.Status != "WAITING" || state.Visits[state.Pending].Node != "alert") || !wet && (state.Status != "COMPLETED" || state.Summary["sky"] != "clear") {
			t.Fatal(state, err)
		}
	}
	if _, _, err := q.Evaluate("sky.unused@1", kernel.Object{"rain": true}); err == nil {
		t.Fatal("unlocked decision")
	}
	digest = "changed"
	if _, _, err := q.Evaluate("sky.check@1", kernel.Object{"rain": true}); err == nil || calls != 2 {
		t.Fatal("unexpected dispatch", calls)
	}
}

func TestChildOutputTypes(t *testing.T) {
	const chain = `apiVersion: wf/v1
kind: Workflow
name: chain
version: v1
namespace: lab
start: source
nodes:
- {id: source, kind: call, uses: lab.echo@1.0.0, bind: {text: $input.text}, edges: {ok: next}}
- {id: next, kind: call, uses: lab.echo@1.0.0, bind: {text: $nodes.source.output.text}, edges: {ok: done}}
- {id: done, kind: end, outcome: COMPLETED, edges: {}}
`
	if _, err := compiler.Compile([]byte(chain)); err != nil {
		t.Fatal(err)
	}
	invalid := strings.Replace(strings.Replace(chain, "lab.echo", "lab.length", 1), "output.text", "output.length", 1)
	if _, err := compiler.Compile([]byte(invalid)); err == nil {
		t.Fatal("integer bound to text")
	}
}
