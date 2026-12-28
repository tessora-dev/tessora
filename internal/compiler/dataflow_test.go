package compiler

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/registry"
	"example.com/tessora/sdk/go/pack"
)

const dataGraph = `apiVersion: wf/v1
kind: Workflow
namespace: lab
name: check
version: 1.0.0
start: first
data:
  profile:
    type: object
    properties:
      name: {type: string, minLength: 1}
      active: {type: boolean, default: true}
      score: {type: integer, default: 9}
      note: {type: string, nullable: true, default: absent}
      items: {type: array, maxItems: 3, items: {type: string}}
nodes:
- {id: first, kind: task, uses: text.echo@1.0.0, bind: {text: $input.profile.name}, edges: {ok: done}}
- {id: done, kind: end, outcome: COMPLETED, bind: {name: $nodes.first.output.text, active: $input.profile.active, score: $input.profile.score, note: $input.profile.note, items: $input.profile.items}, edges: {}}
`

func TestDataflowPaths(t *testing.T) {
	p, e := Compile([]byte(dataGraph))
	if e != nil {
		t.Fatal(e)
	}
	id := 0
	r := kernel.Reducer{Plan: p, ID: func() string { id++; return fmt.Sprint(id) }}
	for _, raw := range []string{`{"name":"Ada","items":[]}`, `{"name":"Ada","active":false,"score":0,"note":null,"items":[]}`, `{"name":"Ada","note":"","items":["a"]}`} {
		var source map[string]any
		json.Unmarshal([]byte(raw), &source)
		s, err := r.Start(kernel.Object{"profile": source})
		if err != nil {
			t.Fatal(err)
		}
		for task := range s.Tasks {
			s, err = r.Success(s, task, kernel.Object{"text": "Ada"})
			if err != nil {
				t.Fatal(err)
			}
		}
		if s.Status != "COMPLETED" || s.Summary["name"] != "Ada" {
			t.Fatal(s.Summary)
		}
		for key, d := range map[string]any{"note": "absent", "score": float64(9), "active": true} {
			if v, present := source[key]; present {
				d = v
			}
			if val, ok := s.Summary[key]; !ok || val != d {
				t.Fatal(key, s.Summary)
			}
		}
	}
	for _, raw := range []string{`{}`, `{"name":null,"items":[]}`, `{"name":"ok","items":[1]}`, `{"name":"ok","items":[],"score":1.5}`, `{"name":"ok","items":["a","b","c","d"]}`, `{"name":"ok","other":false,"items":[]}`} {
		var source map[string]any
		json.Unmarshal([]byte(raw), &source)
		if _, err := r.Start(kernel.Object{"profile": source}); err == nil {
			t.Fatal(raw)
		}
	}
	for _, pair := range [][2]string{{"profile.name", "profile.unknown"}, {"profile.name", "profile.note"}, {"profile.name", "profile.active"}, {"profile.items}", "profile.items.0}"}, {"$nodes.first.output.text", "$nodes.done.output.x"}, {"default: 9", "default: false"}, {"maxItems: 3", "maxItems: 1025"}, {"type: object", "type: object, extra: true"}} {
		if _, err := Compile([]byte(strings.Replace(dataGraph, pair[0], pair[1], 1))); err == nil {
			t.Fatal(pair)
		}
	}
}

func TestDataflowPack(t *testing.T) {
	port, e := pack.Port(pack.Shape{Type: "object", Properties: map[string]pack.Shape{"region": {Type: "string", MinLength: 1}, "values": {Type: "array", MaxItems: 3, Items: &pack.Shape{Type: "integer"}}}})
	if e != nil {
		t.Fatal(e)
	}
	task := pack.Task{Uses: "sample.fetch@1.0.0", Effect: "pure", Inputs: pack.Ports{"x": "number"}, Outputs: pack.Ports{"record": port}}
	c, e := registry.Extend([]pack.Task{task})
	if e != nil {
		t.Fatal(e)
	}
	src := strings.Split(dataGraph, "nodes:")[0] + `nodes:
- {id: first, kind: task, uses: sample.fetch@1.0.0, bind: {x: $input.profile.score}, edges: {ok: next}}
- {id: next, kind: task, uses: text.echo@1.0.0, bind: {text: $nodes.first.output.record.region}, edges: {ok: done}}
- {id: done, kind: end, outcome: COMPLETED, bind: {values: $nodes.first.output.record.values}, edges: {}}
`
	p, e := CompileCatalog([]byte(src), c)
	if e != nil {
		t.Fatal(e)
	}
	if p.AcceptsOutput(task.Uses, map[string]any{"record": map[string]any{"values": []any{true}, "region": "x"}}) {
		t.Fatal("invalid result")
	}
	if _, e := CompileCatalog([]byte(strings.Replace(src, "record.region", "record.values", 1)), c); e == nil {
		t.Fatal("array to text")
	}
	if _, e = CompileCatalog([]byte(strings.Replace(src, "profile.score", "profile.active", 1)), c); e == nil {
		t.Fatal("boolean to number")
	}
}

func TestDataflowReaderIdentity(t *testing.T) {
	task := pack.Task{Uses: "sample.read@1.0.0", Effect: "pure", Inputs: pack.Ports{"file": "artifact"}, Outputs: pack.Ports{"ok": "boolean"}}
	second := task
	second.Uses = "sample.read@2.0.0"
	cat, e := registry.Extend([]pack.Task{task, second})
	if e != nil {
		t.Fatal(e)
	}
	src := strings.Split(dataGraph, "data:")[0] + `data:
  left: {type: artifact}
  right: {type: artifact}
nodes:
- {id: first, kind: task, uses: sample.read@1.0.0, bind: {file: $input.left}, edges: {ok: done}}
- {id: done, kind: end, outcome: COMPLETED, edges: {}}
`
	compile := func(s string) *Plan {
		t.Helper()
		p, e := CompileCatalog([]byte(s), cat)
		if e != nil {
			t.Fatal(e)
		}
		return p
	}
	p := compile(src)
	if !p.permitsReaders(compile(src)) || p.Triggerable() || p.TriggerWorkflow(false) {
		t.Fatal("reader profile")
	}
	for _, next := range []string{strings.ReplaceAll(src, "first", "another"), strings.Replace(src, "@1.", "@2.", 1), strings.Replace(src, "$input.left", "$input.right", 1)} {
		if p.permitsReaders(compile(next)) {
			t.Fatal("expanded reader")
		}
	}
	for _, bad := range []string{strings.Split(src, "data:")[0] + "nodes:" + strings.Split(src, "nodes:")[1], strings.Replace(src, "$input.left", "forged", 1)} {
		if _, e := CompileCatalog([]byte(bad), cat); e == nil {
			t.Fatal("untyped or forged object")
		}
	}
}

func TestDataflowBounds(t *testing.T) {
	def, _ := json.Marshal(strings.Repeat("d", 8192))
	item := pack.Shape{Type: "object", Properties: map[string]pack.Shape{"large": {Type: "string", Default: def}}}
	shape := pack.Shape{Type: "array", Items: &item, MaxItems: 1024}
	input := make([]any, 1024)
	for i := range input {
		input[i] = map[string]any{}
	}
	if _, ok := shape.Normalize(input); ok {
		t.Fatal("expanded default exceeded budget")
	}
}

func TestDataflowParallel(t *testing.T) {
	src := strings.Split(dataGraph, "nodes:")[0] + `nodes:
- {id: first, kind: fork, edges: {left: count, right: echo}, pair: both}
- {id: count, kind: task, uses: text.length@1.0.0, bind: {text: $input.profile.name}, edges: {ok: both}}
- {id: echo, kind: task, uses: text.echo@1.0.0, bind: {text: $input.profile.name}, edges: {ok: both}}
- {id: both, kind: join, pair: first, edges: {ok: done}}
- {id: done, kind: end, outcome: COMPLETED, edges: {}, bind: {length: $nodes.count.output.length, name: $nodes.echo.output.text}}
`
	p, e := Compile([]byte(src))
	if e != nil {
		t.Fatal(e)
	}
	id := 0
	r := kernel.Reducer{Plan: p, ID: func() string { id++; return fmt.Sprint(id) }}
	for _, order := range [][]string{{"echo", "count"}, {"count", "echo"}} {
		s, e := r.Start(kernel.Object{"profile": kernel.Object{"name": "Ada", "items": []any{}}})
		if e != nil {
			t.Fatal(e)
		}
		for _, node := range order {
			for k, task := range s.Tasks {
				if task.Node != node {
					continue
				}
				out := kernel.Object{"text": "Ada"}
				if node == "count" {
					out = kernel.Object{"length": float64(3)}
				}
				s, e = r.Success(s, k, out)
				if e != nil {
					t.Fatal(e)
				}
			}
		}
		b, _ := json.Marshal(s.Summary)
		if s.Status != "COMPLETED" || string(b) != `{"length":3,"name":"Ada"}` {
			t.Fatal(order, s.Status, string(b))
		}
	}
}
