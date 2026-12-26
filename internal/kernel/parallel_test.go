package kernel_test

import (
	"encoding/json"
	"example.com/tessora/internal/compiler"
	"example.com/tessora/internal/kernel"
	"strconv"
	"strings"
	"testing"
)

func TestNestedGenerations(t *testing.T) {
	src := `apiVersion: wf/v1
kind: Workflow
namespace: lab
name: repeat
version: 1.0.0
start: outer
nodes:
- {id: outer, kind: fork, maxVisits: 2, pair: both, edges: {x: split, y: b}}
- {id: split, kind: fork, maxVisits: 2, pair: race, edges: {x: a, y: c}}
- {id: a, kind: task, maxVisits: 2, uses: text.echo@1.0.0, bind: {text: first}, edges: {ok: race}}
- {id: b, kind: task, maxVisits: 2, uses: text.echo@1.0.0, bind: {text: second}, edges: {ok: both}}
- {id: c, kind: task, maxVisits: 2, uses: text.echo@1.0.0, bind: {text: third}, edges: {ok: race}}
- {id: race, kind: join, uses: any, pair: split, maxVisits: 2, edges: {ok: both}}
- {id: both, kind: join, uses: all, pair: outer, maxVisits: 2, edges: {ok: route}}
- {id: route, kind: decision, uses: test.route, maxVisits: 2, bind: {value: $nodes.b.output.text}, edges: {again: outer, stop: done}}
- {id: done, kind: end, edges: {}, outcome: COMPLETED, bind: {branches: $nodes.race.output.branches}}
`
	d := compiler.Decision{Contract: compiler.Contract{Inputs: compiler.Ports{"value": "string"}, Outcomes: []string{"again", "stop"}}, Lock: func() (string, error) { return strings.Repeat("1", 64), nil }, Evaluate: func(in map[string]any) (string, map[string]any, error) {
		return in["value"].(string), kernel.Object{}, nil
	}}
	plan, err := compiler.CompileWithProfile([]byte(src), compiler.Profile{Decisions: map[string]compiler.Decision{"test.route": d}})
	if err != nil {
		t.Fatal(err)
	}
	for _, last := range []string{"again", "stop"} {
		i := 0
		r := kernel.Reducer{Plan: plan, ID: func() string { i++; return strconv.Itoa(i) }}
		s, err := r.Start(kernel.Object{})
		if err != nil {
			t.Fatal(err)
		}
		for j, node := range []string{"a", "b", "b", "c"} {
			raw, err := json.Marshal(s)
			if err != nil {
				t.Fatal(err)
			}
			var prev kernel.State
			if err = json.Unmarshal(raw, &prev); err != nil {
				t.Fatal(err)
			}
			var id string
			for k, task := range prev.Tasks {
				if task.Node == node && task.State == "QUEUED" {
					id = k
				}
			}
			value := "again"
			if j == 2 {
				value = last
			}
			s, err = r.Success(prev, id, kernel.Object{"text": value})
			if err != nil {
				t.Fatal(j, err)
			}
		}
		if last == "stop" {
			if s.Status != "COMPLETED" || s.Summary["branches"].([]any)[0] != "y" {
				t.Fatal(s)
			}
		} else if s.Status != "INCIDENT" || s.Events[len(s.Events)-1].Data["code"] != "LOOP_LIMIT" {
			t.Fatal(s)
		}
	}
}
