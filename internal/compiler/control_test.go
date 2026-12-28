package compiler

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"example.com/tessora/internal/canonical"
	"example.com/tessora/internal/kernel"
)

const flowControl = `apiVersion: wf/v1
kind: Workflow
name: control
version: 1.0.0
namespace: lab
start: first
control: {version: 1, vars: {n: 0, picked: initial}}
data:
  limit: {type: integer, default: 2}
  mark: {type: string, nullable: true, default: absent}
  labels: {type: array, maxItems: 4, items: {type: string, minLength: 1}}
nodes:
`
const countBody = `- {id: first, kind: while, bind: {when: {lt: [$vars.n, $input.limit]}, limit: 3}, edges: {body: step, done: finish}}
- {id: step, kind: set, bind: {n: {add: [$vars.n, 1]}}, edges: {ok: first}}
- {id: finish, kind: end, outcome: COMPLETED, bind: {n: $vars.n}, edges: {}}
`

func reducerFor(t *testing.T, src string) kernel.Reducer {
	t.Helper()
	p, e := Compile([]byte(src))
	if e != nil {
		t.Fatal(e)
	}
	again, e := Compile(p.Graph())
	if e != nil || again.Digest() != p.Digest() {
		t.Fatal("unstable pin", e)
	}
	i := 0
	return kernel.Reducer{Plan: p, ID: func() string { i++; return fmt.Sprint(i) }}
}
func TestControlBounds(t *testing.T) {
	for _, tc := range []struct {
		kind  string
		limit int
		want  float64
	}{{"while", 0, 0}, {"doWhile", 0, 1}, {"while", 3, 3}, {"doWhile", 2, 2}, {"while", 4, -1}} {
		src := flowControl + strings.Replace(countBody, "while", tc.kind, 1)
		s, e := reducerFor(t, src).Start(kernel.Object{"labels": []any{}, "limit": tc.limit})
		if e != nil {
			t.Fatal(e)
		}
		if tc.want < 0 {
			if s.Status != "INCIDENT" || s.Events[len(s.Events)-1].Data["code"] != "LOOP_LIMIT" || s.Counts()["step"] != 3 {
				t.Fatal(s.Status, s.Counts())
			}
		} else if s.Status != "COMPLETED" || s.Summary["n"] != tc.want {
			t.Fatal(tc, s.Status, s.Summary)
		}
	}
}
func TestControlPresence(t *testing.T) {
	src := flowControl + `- id: first
  kind: if
  bind:
    when:
      and:
      - {in: [abc, $input.labels]}
      - {contains: [abcdef, bc]}
      - {ge: [{size: [$input.labels]}, 1]}
      - {or: [{not: [{present: [$input.mark]}]}, {isNull: [$input.mark]}]}
  edges: {then: yes, else: no}
- {id: yes, kind: end, outcome: COMPLETED, edges: {}}
- {id: no, kind: end, outcome: REJECTED, edges: {}}
`
	r := reducerFor(t, src)
	for _, v := range []any{"omitted", nil, "", "abc"} {
		in := kernel.Object{"labels": []any{"abc"}}
		want := "REJECTED"
		if v != "omitted" {
			in["mark"] = v
		}
		if v == "omitted" || v == nil {
			want = "COMPLETED"
		}
		s, e := r.Start(in)
		if e != nil || s.Status != want {
			t.Fatal(v, s.Status, e)
		}
	}
}
func TestControlJumps(t *testing.T) {
	raw, e := os.ReadFile("../../examples/control.yaml")
	if e != nil {
		t.Fatal(e)
	}
	r := reducerFor(t, string(raw))
	for _, items := range [][]any{{}, {"one", "skip", "two", "stop", "three"}} {
		s, e := r.StartExecution(kernel.Object{"items": items}, "root")
		if e != nil {
			t.Fatal(e)
		}
		for _, want := range []string{"one", "two"} {
			if len(items) == 0 {
				break
			}
			b, _ := json.Marshal(s)
			var restored kernel.State
			if e = json.Unmarshal(b, &restored); e != nil {
				t.Fatal(e)
			}
			for id, task := range restored.Tasks {
				if task.State != "QUEUED" {
					continue
				}
				if restored.Visits[task.Visit].Input["text"] != want {
					t.Fatal(want)
				}
				s, e = r.Success(restored, id, kernel.Object{"text": want})
				if e != nil {
					t.Fatal(e)
				}
				after, _ := json.Marshal(restored)
				if string(b) != string(after) {
					t.Fatal("mutated prior snapshot")
				}
			}
		}
		if s.Status != "COMPLETED" || s.Summary["execution"] != "root" {
			t.Fatal(s.Status)
		}
		if len(items) > 0 && (s.Summary["count"] != float64(2) || s.Summary["last"] != "two" || len(s.Tasks) != 2) {
			t.Fatal(s.Summary)
		}
	}
}
func TestControlNested(t *testing.T) {
	src := flowControl + `- {id: first, kind: forEach, bind: {items: $input.labels, limit: 4}, edges: {body: inner, done: finish}}
- {id: inner, kind: doWhile, bind: {when: {lt: [$vars.n, 2]}, limit: 3}, edges: {body: step, done: record}}
- {id: step, kind: set, bind: {n: {add: [$vars.n, 1]}}, edges: {ok: inner}}
- {id: record, kind: set, bind: {picked: $item}, edges: {ok: first}}
- {id: finish, kind: end, outcome: COMPLETED, bind: {n: $vars.n, label: $vars.picked}, edges: {}}
`
	s, e := reducerFor(t, src).Start(kernel.Object{"labels": []any{"one", "two"}})
	if e != nil || s.Status != "COMPLETED" || s.Summary["label"] != "two" || s.Summary["n"] != float64(3) {
		t.Fatal(e, s.Status, s.Summary)
	}
}

const parallelBody = `- {id: first, kind: fork, pair: both, edges: {left: a, right: b}}
- {id: a, kind: task, uses: text.echo@1.0.0, bind: {text: left}, edges: {ok: set_a}}
- {id: b, kind: task, uses: text.echo@1.0.0, bind: {text: right}, edges: {ok: set_b}}
- {id: set_a, kind: set, bind: {picked: $nodes.a.output.text}, edges: {ok: both}}
- {id: set_b, kind: set, bind: {picked: $nodes.b.output.text}, edges: {ok: both}}
- {id: both, kind: join, pair: first, bind: {picked: left}, edges: {ok: finish}}
- {id: finish, kind: end, outcome: COMPLETED, edges: {}, bind: {winner: $vars.picked}}
`

func TestControlFrames(t *testing.T) {
	r := reducerFor(t, flowControl+parallelBody)
	for _, order := range []string{"ab", "ba"} {
		s, e := r.Start(kernel.Object{"labels": []any{}})
		if e != nil {
			t.Fatal(e)
		}
		for _, id := range order {
			for k, task := range s.Tasks {
				if task.Node != string(id) {
					continue
				}
				s, e = r.Success(s, k, s.Visits[task.Visit].Input)
				if e != nil {
					t.Fatal(e)
				}
			}
		}
		if s.Status != "COMPLETED" || s.Summary["winner"] != "left" || len(s.Control.Frames) != 1 {
			t.Fatal(s.Status, s.Summary)
		}
	}
}
func TestControlReject(t *testing.T) {
	raw, e := os.ReadFile("../../examples/control.yaml")
	if e != nil {
		t.Fatal(e)
	}
	for _, src := range []string{
		strings.Replace(flowControl+countBody, "limit: 3", "limit: 0", 1),
		strings.Replace(flowControl+countBody, "lt:", "clock:", 1),
		strings.Replace(flowControl+countBody, "lt:", "and:", 1),
		strings.Replace(flowControl+countBody, "$vars.n", "$item", 1),
		strings.Replace(flowControl+countBody, "ok: first", "ok: step", 1),
		strings.Replace(flowControl+countBody, "$vars.n", "$input.mark", 1),
		strings.Replace(flowControl+countBody, "$vars.n", "$execution.actor", 1),
		strings.Replace(flowControl+parallelBody, "bind: {picked: left},", "", 1),
		strings.Replace(flowControl+parallelBody, "picked: $nodes.a.output.text", "n: 1", 1),
		strings.Replace(flowControl+parallelBody, "picked: left", "picked: missing", 1),
		strings.Replace(flowControl+parallelBody, "kind: join,", "kind: join, uses: any,", 1),
		strings.Replace(flowControl+parallelBody, "$nodes.a.output", "$nodes.b.output", 1),
		strings.Replace(string(raw), "stop: stop, default", "stop: stop, default", 1) + "bad: true\n",
		strings.Replace(string(raw), "cases: {skip: skip", "cases: {skip: stop", 1),
		strings.Replace(string(raw), "kind: break, edges: {ok: finish}", "kind: break, edges: {ok: first}", 1),
		strings.Replace(string(raw), "last: $vars.last", "last: $item", 1),
	} {
		if _, e := Compile([]byte(src)); e == nil {
			t.Fatalf("accepted %s", src)
		}
	}
}

func TestControlLoopBarrier(t *testing.T) {
	r := reducerFor(t, flowControl+`- {id: first, kind: while, bind: {when: {lt: [$vars.n, 2]}, limit: 2}, edges: {body: fan, done: finish}}
- {id: fan, kind: fork, pair: both, edges: {left: increment, right: both}}
- {id: increment, kind: set, bind: {n: {add: [$vars.n, 1]}}, edges: {ok: both}}
- {id: both, kind: join, pair: fan, bind: {n: left}, edges: {ok: first}}
- {id: finish, kind: end, outcome: COMPLETED, bind: {n: $vars.n}, edges: {}}
`)
	s, e := r.Start(kernel.Object{"labels": []any{}})
	if e != nil || s.Status != "COMPLETED" || s.Summary["n"] != float64(2) || len(s.Control.Frames) != 1 {
		t.Fatal(e, s.Status, s.Summary)
	}
}

func TestControlFrameLimit(t *testing.T) {
	src := flowControl + `- {id: first, kind: forEach, bind: {items: $input.labels, limit: 4}, edges: {body: fan, done: finish}}
- {id: fan, kind: fork, pair: both, edges: {a: both, b: both, c: both, d: both}}
- {id: both, kind: join, pair: fan, edges: {ok: first}}
- {id: finish, kind: end, outcome: COMPLETED, edges: {}}
`
	s, e := reducerFor(t, src).Start(kernel.Object{"labels": []any{strings.Repeat("x", 60000)}})
	if e != nil || s.Status != "INCIDENT" || s.Events[len(s.Events)-1].Data["code"] != "LIMIT_EXCEEDED" {
		t.Fatal(e, s.Status)
	}
	d, err := canonical.Digest(s.Control)
	if err != nil || d != s.Events[len(s.Events)-2].Data["digest"] || len(s.Control.Frames) != 1 {
		t.Fatal("unsealed frame change")
	}
}

func TestControlReplay(t *testing.T) {
	raw, e := os.ReadFile("../../examples/control.yaml")
	if e != nil {
		t.Fatal(e)
	}
	r := reducerFor(t, string(raw))
	s, e := r.Start(kernel.Object{"items": []any{"one", "two"}})
	if e != nil {
		t.Fatal(e)
	}
	var first string
	for _, text := range []string{"one", "two"} {
		for id, task := range s.Tasks {
			if task.State != "QUEUED" {
				continue
			}
			if first == "" {
				first = id
			}
			s, e = r.Success(s, id, kernel.Object{"text": text})
			if e != nil {
				t.Fatal(e)
			}
			break
		}
	}
	replay, e := r.Success(s, first, kernel.Object{"text": "one"})
	if e != nil || replay.Status != "COMPLETED" || len(replay.Events) != len(s.Events) {
		t.Fatal(e, replay.Status)
	}
	if _, e = r.Success(s, first, kernel.Object{"text": "two"}); e != kernel.ErrConflict {
		t.Fatal("accepted a different iteration", e)
	}
}
func TestControlCancelNested(t *testing.T) {
	r := reducerFor(t, flowControl+`- {id: first, kind: fork, pair: outer, edges: {a: fan, b: outer}}
- {id: fan, kind: fork, pair: inner, edges: {left: a, right: b}}
- {id: a, kind: task, uses: text.echo@1.0.0, bind: {text: left}, edges: {ok: inner}}
- {id: b, kind: task, uses: text.echo@1.0.0, bind: {text: right}, edges: {ok: inner}}
- {id: inner, kind: join, pair: fan, edges: {ok: outer}}
- {id: outer, kind: join, pair: first, uses: any, edges: {ok: finish}}
- {id: finish, kind: end, outcome: COMPLETED, edges: {}}
`)
	s, e := r.Start(kernel.Object{"labels": []any{}})
	if e != nil || s.Status != "COMPLETED" || len(s.Control.Frames) != 1 || len(s.Tasks) != 2 {
		t.Fatal(e, s.Status)
	}
	for id, task := range s.Tasks {
		if task.State != "CANCELLED" {
			t.Fatal(task)
		}
		if _, e = r.Success(s, id, kernel.Object{"text": "late"}); e != kernel.ErrConflict {
			t.Fatal(e)
		}
	}
}
