package compiler

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"example.com/tessora/internal/registry"
	"example.com/tessora/sdk/go/pack"
)

// found compiles src and names each problem as "CODE node pointer".
func found(t *testing.T, src string, profile Profile) []string {
	t.Helper()
	_, err := CompileWithProfile([]byte(src), profile)
	var out []string
	for _, d := range Problems(err) {
		out = append(out, d.Code+" "+d.Node+" "+d.Pointer)
	}
	if err != nil && out == nil {
		t.Fatalf("not a diagnostic: %v", err)
	}
	return out
}

// told names each problem as "pointer: message".
func told(err error) []string {
	var out []string
	for _, d := range Problems(err) {
		out = append(out, d.Pointer+": "+d.Message)
	}
	return out
}

func same(t *testing.T, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func change(src string, pairs ...string) string {
	for i := 0; i < len(pairs); i += 2 {
		if !strings.Contains(src, pairs[i]) {
			panic("fixture has no " + pairs[i])
		}
		src = strings.Replace(src, pairs[i], pairs[i+1], 1)
	}
	return src
}

func example(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("../../examples/" + name + ".yaml")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

const station = `apiVersion: wf/v1
kind: Workflow
name: station
version: v1
namespace: observatory
start: alert
nodes:
- {id: alert, kind: wait, correlate: station, deadline: PT1H, bind: {station: $input.sensor}, edges: {received: verify, timeout: done}}
- {id: verify, kind: human, assign: forecaster, bind: {signal: $nodes.alert.output.signal, grade: $input.grade}, edges: {record: done}}
- {id: done, kind: end, outcome: COMPLETED, bind: {sensor: $input.sensor}, edges: {}}
`

var stationProfile = Profile{
	Inputs:       Ports{"sensor": "string", "grade": "string"},
	Assignments:  map[string]Contract{"forecaster": {Inputs: Ports{"signal": "string", "grade": "string"}, Outcomes: []string{"record"}}},
	Correlations: map[string]Contract{"station": {Inputs: Ports{"station": "string"}, Outputs: Ports{"signal": "string"}, Outcomes: []string{"received", "timeout"}}},
}

// Item 47. Every bind problem of a flow comes back from one compilation, in
// the order the compiler checks them.
func TestEveryBindProblem(t *testing.T) {
	if got := found(t, station, stationProfile); got != nil {
		t.Fatal("the station fixture must compile", got)
	}
	for _, tc := range []struct {
		name    string
		src     string
		profile Profile
		want    []string
	}{
		{"three nodes of a plain graph, along the flow", change(fixture(t),
			"length: $nodes.count.output.length", "length: $nodes.count.output.price",
			"text: $input.text", "text: $input.price",
			"text: $input.text", "text: $nodes.count.output.length"), Profile{}, []string{
			"UNKNOWN_PORT count /nodes/1/bind/text",
			"PATH_UNAVAILABLE echo /nodes/2/bind/text",
			"UNKNOWN_PORT done /nodes/4/bind/length",
		}},
		{"three fields of one node, then the input it lacks", change(fixture(t),
			"text: $input.text", "txt: $input.text\n    other: 1\n    more: $nodes.echo.output.text"), Profile{}, []string{
			"UNKNOWN_PORT count /nodes/1/bind/more",
			"UNKNOWN_PORT count /nodes/1/bind/other",
			"UNKNOWN_PORT count /nodes/1/bind/txt",
			"INVALID_SCHEMA count /nodes/1/bind/text",
		}},
		{"a typed graph, by node", change(dataGraph,
			"$input.profile.name", "$input.profile.unknown",
			"$nodes.first.output.text", "$nodes.done.output.x",
			"$input.profile.active", "$input.profile.nope"), Profile{}, []string{
			"UNKNOWN_PORT done /nodes/1/bind/active",
			"PATH_UNAVAILABLE done /nodes/1/bind/name",
			"UNKNOWN_PORT first /nodes/0/bind/text",
		}},
		{"a control graph: a task, a set and the end", change(example(t, "control"),
			"bind: {text: $item}", "bind: {text: $vars.count}",
			"last: $nodes.work.output.text", "last: $nodes.nope.output.text",
			"count: $vars.count, last", "count: $vars.nope, last"), Profile{}, []string{
			"PATH_UNAVAILABLE finish /nodes/6/bind/count",
			"INVALID_SCHEMA save /nodes/5/bind/last",
			"INVALID_SCHEMA work /nodes/4/bind/text",
		}},
		{"nodes of a profile", change(station,
			"station: $input.sensor", "station: 5",
			"signal: $nodes.alert.output.signal", "signal: $nodes.alert.output.nope",
			"grade: $input.grade", "grade: $input.nope"), stationProfile, []string{
			"INVALID_SCHEMA alert /nodes/0/bind/station",
			"INVALID_SCHEMA verify /nodes/1/bind/grade",
			"INVALID_SCHEMA verify /nodes/1/bind/signal",
		}},
		{"an input a profile node lacks, and a later node", change(station,
			"station: $input.sensor", "other: $input.sensor",
			"grade: $input.grade", "grade: $input.nope"), stationProfile, []string{
			"INVALID_SCHEMA alert /nodes/0/bind/station",
			"INVALID_SCHEMA alert /nodes/0/bind/other",
			"INVALID_SCHEMA verify /nodes/1/bind/grade",
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := found(t, tc.src, tc.profile)
			if !slices.Equal(got, tc.want) {
				t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(tc.want, "\n"))
			}
			// Map order must not reach the result.
			for range 40 {
				if again := found(t, tc.src, tc.profile); !slices.Equal(again, got) {
					t.Fatalf("order changed\n%s\n%s", strings.Join(got, "\n"), strings.Join(again, "\n"))
				}
			}
		})
	}
}

// One problem is the value it always was, and a list still answers a caller
// that asks for one diagnostic with the problem the compiler used to stop at.
func TestFirstProblemUnchanged(t *testing.T) {
	_, err := Compile([]byte(change(fixture(t), "count.output.length", "count.output.price")))
	if d, ok := err.(*Diagnostic); !ok || d.Pointer != "/nodes/4/bind/length" || len(Problems(err)) != 1 {
		t.Fatalf("one problem must stay a *Diagnostic, got %T %v", err, err)
	}
	_, err = Compile([]byte(change(fixture(t), "text: $input.text", "text: $input.price", "count.output.length", "count.output.price")))
	var first *Diagnostic
	if _, ok := err.(Diagnostics); !ok || !errors.As(err, &first) || first.Node != "count" || first.Code != "UNKNOWN_PORT" {
		t.Fatalf("got %T %v", err, err)
	}
	if text := err.Error(); !strings.Contains(text, "/nodes/1/bind/text") || !strings.Contains(text, "/nodes/4/bind/length") {
		t.Fatal(text)
	}
	if Problems(nil) != nil || Problems(errors.New("other")) != nil {
		t.Fatal("only a compiler diagnostic is a problem")
	}
}

// Another kind of problem stops the check as it always did. Found first it
// stands alone. Found after bind problems it is the last entry.
func TestOtherProblemsStop(t *testing.T) {
	bad := change(fixture(t), "text: $input.text", "text: $input.price", "count.output.length", "count.output.price")
	for _, tc := range []struct {
		name, src string
		want      []string
	}{
		{"an edge to nowhere, checked before any bind", change(bad, "ok: done", "ok: absent"),
			[]string{"INVALID_SCHEMA both /nodes/3/edges/ok"}},
		{"a node nothing reaches, checked after every bind", bad + "- {id: spare, kind: end, edges: {}, outcome: COMPLETED}\n",
			[]string{"UNKNOWN_PORT count /nodes/1/bind/text", "UNKNOWN_PORT done /nodes/4/bind/length", "INVALID_SCHEMA spare /nodes/5/id"}},
		{"a typed graph with a node nothing reaches", change(dataGraph, "$input.profile.name", "$input.profile.unknown", "$input.profile.active", "$input.profile.nope") +
			"- {id: spare, kind: end, outcome: COMPLETED, edges: {}}\n",
			[]string{"UNKNOWN_PORT done /nodes/1/bind/active", "UNKNOWN_PORT first /nodes/0/bind/text", "INVALID_SCHEMA spare /nodes/2/id"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := found(t, tc.src, Profile{}); !slices.Equal(got, tc.want) {
				t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(tc.want, "\n"))
			}
		})
	}
}

// A source of 1 MiB can hold tens of thousands of bindings, and a problem
// can list every node that is available. The list is cut and says so.
func TestProblemLimit(t *testing.T) {
	src := "apiVersion: wf/v1\nkind: Workflow\nnamespace: lab\nname: many\nversion: v1\nstart: t0\nnodes:\n"
	const tasks = MaxProblems/2 + 10
	for i := range tasks {
		next := fmt.Sprintf("t%d", i+1)
		if i == tasks-1 {
			next = "done"
		}
		src += fmt.Sprintf("- {id: t%d, kind: task, uses: text.echo@1.0.0, bind: {text: $input.text, a: 1, b: 1}, edges: {ok: %s}}\n", i, next)
	}
	src += "- {id: done, kind: end, edges: {}, outcome: COMPLETED}\n"
	got := found(t, src, Profile{})
	if len(got) != MaxProblems+1 || got[0] != "UNKNOWN_PORT t0 /nodes/0/bind/a" || got[MaxProblems] != "LIMIT_EXCEEDED  /nodes" {
		t.Fatal(len(got), got)
	}
	if slices.Index(got, "LIMIT_EXCEEDED  /nodes") != MaxProblems {
		t.Fatal("the limit is named once, last")
	}
}

// A failure that is no problem of the source (a number too large for the
// node) used to be out of reach behind the first bind problem. It still is:
// the bind problems come back, and the first is the one from before.
func TestFailureAfterBindProblem(t *testing.T) {
	src := change(station, "bind: {station: $input.sensor}", "bind: {}", "kind: human,", "kind: human, maxVisits: 1e30,")
	_, err := CompileWithProfile([]byte(src), stationProfile)
	same(t, told(err), "/nodes/0/bind: expected declared inputs", "/nodes/0/bind/station: missing input")
	if _, err = CompileWithProfile([]byte(change(station, "kind: human,", "kind: human, maxVisits: 1e30,")), stationProfile); err == nil || Problems(err) != nil {
		t.Fatal("alone it is not a problem of the source", err)
	}
	wrapped := fmt.Errorf("pack: %w", issue("INVALID_SCHEMA", "a", "/x", "m"))
	if got := Problems(wrapped); len(got) != 1 || got[0].Pointer != "/x" {
		t.Fatal("a wrapped problem is still one", got)
	}
	if got := Problems(fmt.Errorf("pack: %w", Diagnostics{issue("A", "", "/1", ""), issue("B", "", "/2", "")})); len(got) != 2 {
		t.Fatal("a wrapped list keeps its entries", got)
	}
}

// The problem that stops the check is reported even when the list is cut.
func TestProblemLimitKeepsTheStop(t *testing.T) {
	src := "apiVersion: wf/v1\nkind: Workflow\nnamespace: lab\nname: many\nversion: v1\nstart: done\nnodes:\n- id: done\n  kind: end\n  outcome: COMPLETED\n  edges: {}\n  bind:\n"
	for i := range MaxProblems + 1 {
		src += fmt.Sprintf("    f%03d: $bad\n", i)
	}
	got := found(t, src+"- {id: spare, kind: end, edges: {}, outcome: COMPLETED}\n", Profile{})
	if len(got) != MaxProblems+2 || got[MaxProblems] != "INVALID_SCHEMA spare /nodes/1/id" || got[MaxProblems+1] != "LIMIT_EXCEEDED  /nodes" {
		t.Fatal(len(got), got[max(0, len(got)-3):])
	}
}

// The inputs of a Pack's task are a map. Neither the order of the inputs a
// node lacks nor the field blamed for two types on one run input may
// follow it.
func TestPackOrder(t *testing.T) {
	src := func(bind string) []byte {
		return []byte("apiVersion: wf/v1\nkind: Workflow\nnamespace: lab\nname: two\nversion: 1.0.0\nstart: verify\nnodes:\n" +
			"- {id: verify, kind: task, uses: demo.two@1.0.0, bind: " + bind + ", edges: {ok: done}}\n- {id: done, kind: end, outcome: COMPLETED, edges: {}}\n")
	}
	for range 60 {
		cat, err := registry.Extend([]pack.Task{{Uses: "demo.two@1.0.0", Effect: "pure",
			Inputs: pack.Ports{"asset": "string", "broken": "boolean", "crew": "string", "defect": "boolean"}, Outputs: pack.Ports{"hold": "boolean"}}})
		if err != nil {
			t.Fatal(err)
		}
		_, err = CompileCatalog(src("{}"), cat)
		same(t, told(err), "/nodes/0/bind/asset: missing required input", "/nodes/0/bind/broken: missing required input",
			"/nodes/0/bind/crew: missing required input", "/nodes/0/bind/defect: missing required input")
		_, err = CompileCatalog(src("{asset: $input.shared, broken: $input.shared, crew: $input.shared, defect: $input.shared}"), cat)
		same(t, told(err), "/nodes/0/bind/asset: incompatible run input", "/nodes/0/bind/crew: incompatible run input")
	}
}

// Two branches break the same rule. Both are named, in a fixed order.
func TestBranchOrder(t *testing.T) {
	a := strings.Repeat("a", 64)
	src := "apiVersion: wf/v1\nkind: Workflow\nnamespace: lab\nname: recover\nversion: 1.0.0\nstart: fork\nnodes:\n" +
		"- {id: fork, kind: fork, pair: merge, edges: {a: one, b: two}}\n" +
		"- {id: one, kind: call, uses: 'release:" + a + "', bind: {input: $input, restarts: 1}, edges: {ok: merge}}\n" +
		"- {id: two, kind: call, uses: 'release:" + a + "', bind: {input: $input, restarts: 1}, edges: {ok: merge}}\n" +
		"- {id: merge, kind: join, pair: fork, edges: {ok: done}}\n- {id: done, kind: end, edges: {}, outcome: COMPLETED}\n"
	for range 60 {
		_, err := Compile([]byte(src))
		same(t, told(err), "/nodes/1/bind/restarts: restart requires a sequential root", "/nodes/2/bind/restarts: restart requires a sequential root")
	}
}

// Going on after a bind problem must not check a field against nothing, lose
// the inputs a node lacks, or say one thing twice.
func TestGoingOn(t *testing.T) {
	compile := func(src string, profile Profile) []string {
		_, err := CompileWithProfile([]byte(src), profile)
		return told(err)
	}
	t.Run("a field a profile node does not declare", func(t *testing.T) {
		same(t, compile(change(station, "station: $input.sensor", "other: $input.sensor"), stationProfile),
			"/nodes/0/bind/station: missing input", "/nodes/0/bind/other: undeclared input")
		same(t, compile(change(station, "station: $input.sensor", "other: hello"), stationProfile),
			"/nodes/0/bind/station: missing input", "/nodes/0/bind/other: undeclared input")
	})
	t.Run("a profile node with the wrong number of fields", func(t *testing.T) {
		same(t, compile(change(station, "bind: {signal: $nodes.alert.output.signal, grade: $input.grade}", "bind: {other: 1}"), stationProfile),
			"/nodes/1/bind: expected declared inputs", "/nodes/1/bind/grade: missing input", "/nodes/1/bind/signal: missing input", "/nodes/1/bind/other: undeclared input")
	})
	t.Run("a typed node with a field renamed", func(t *testing.T) {
		same(t, compile(change(dataGraph, "bind: {text: $input.profile.name}", "bind: {other: $input.profile.name}"), Profile{}),
			"/nodes/0/bind/other: unknown port", "/nodes/0/bind/text: missing input")
	})
	t.Run("a child call without its input, once", func(t *testing.T) {
		same(t, compile(change(example(t, "ordered-batch"), "input: {text: begin, position: -1}", "input: null"), Profile{}),
			"/nodes/0/bind/input: missing input")
	})
	t.Run("a field name with a slash or a tilde", func(t *testing.T) {
		same(t, compile(change(station, "bind: {sensor: $input.sensor}", `bind: {"a~1b": $input.nope, "a/b": $input.sensor}`), stationProfile),
			"/nodes/2/bind/a~01b: unavailable binding")
		same(t, compile(change(fixture(t), "text: $input.text", `text: $input.text`+"\n    \"a/b\": 1"), Profile{}),
			"/nodes/1/bind/a~1b: unknown task input")
	})
}

// A control step with the wrong edges is not a bind problem. It ends the
// check as before, though the compiler reports it at the step's bind.
func TestControlEdgesStop(t *testing.T) {
	src := change(example(t, "control"),
		"edges: {skip: next, stop: leave, default: work}", "edges: {skip: next, stop: leave, default: work, more: work}",
		"count: $vars.count, last", "count: $vars.nope, last")
	_, err := Compile([]byte(src))
	same(t, told(err), "/nodes/1/bind: invalid control expression, edge set or variable scope")
	// The same step with a wrong value goes on to the end node.
	src = change(example(t, "control"), "value: $item,", "value: $vars.nope,", "count: $vars.count, last", "count: $vars.nope, last")
	_, err = Compile([]byte(src))
	same(t, told(err), "/nodes/1/bind/value: invalid control expression or variable scope", "/nodes/6/bind/count: reference outside producer scope")
}

// An option written under bind has its problem recorded like a field, and
// the check goes on to the other options, the other fields and the other
// nodes.
func TestOptionsUnderBind(t *testing.T) {
	batch := example(t, "ordered-batch")
	compile := func(src string) []string {
		_, err := Compile([]byte(src))
		return told(err)
	}
	const size = "require integral limit (1..256) and window (1..min(limit,16))"
	same(t, compile(change(batch, "limit: 8", "limit: 0", "window: 2", "window: 0",
		"header: $nodes.first.output.result.text", "header: $input.missing")),
		"/nodes/1/bind/limit: "+size, "/nodes/1/bind/window: "+size, "/nodes/2/bind/header: unknown field or unsafe traversal")
	same(t, compile(change(batch, "restarts: 1", "restarts: 9", "project: {text: $item.label, position: $index}", "project: {text: label, position: 5}")),
		"/nodes/1/bind/restarts: expected an integer from 1 to 3", "/nodes/1/bind/project/position: expected a path", "/nodes/1/bind/project/text: expected a path")
	same(t, compile(change(batch, "input: {text: begin, position: -1}", "input: {text: begin, position: -1}\n    inheritCase: yes\n    compensate: nope\n    restarts: 1.5")),
		"/nodes/0/bind/restarts: expected an integer from 1 to 3", "/nodes/0/bind/compensate: expected a distinct pinned workflow",
		"/nodes/0/bind/inheritCase: require true, a case-bound parent and no child replay")
	// A result that cannot be read is one problem here and one where it is used.
	same(t, compile(change(batch, "returns: {text: {type: string, minLength: 1}, position: {type: integer}}\n  edges: {ok: batch}", "returns: 5\n  edges: {ok: batch}")),
		"/nodes/0/bind/returns: expected closed result fields without defaults or artifacts", "/nodes/2/bind/header: no typed output")
	// A good option next to a bad one is still taken out of the inputs.
	same(t, compile(change(batch, "window: 2", "window: 99")), "/nodes/1/bind/window: "+size)
}

// A control step names each field of its bind that has a problem: one it
// lacks, one it does not take, and a value that is not right.
func TestControlFields(t *testing.T) {
	flow := example(t, "control")
	compile := func(src string) []string {
		_, err := Compile([]byte(src))
		return told(err)
	}
	const wrong = "invalid control expression or variable scope"
	same(t, compile(change(flow, "bind: {last: $nodes.work.output.text, count: {add: [$vars.count, 1]}}", "bind: {last: $vars.absent, count: $vars.unknown, other: 1}")),
		"/nodes/5/bind/count: "+wrong, "/nodes/5/bind/last: "+wrong, "/nodes/5/bind/other: "+wrong)
	same(t, compile(change(flow, "cases: {skip: skip, stop: stop}", "cases: {skip: 5, stop: stop}", "value: $item,", "extra: 1, value: $item,")),
		"/nodes/1/bind/extra: not a field of this step", "/nodes/1/bind/cases/skip: "+wrong)
	same(t, compile(change(flow, "bind: {value: $item, cases: {skip: skip, stop: stop}}", "bind: {cases: {skip: skip, stop: stop}}")),
		"/nodes/1/bind/value: missing field")
	// A loop's limit is found where the loops are walked, before the fields.
	same(t, compile(change(flow, "bind: {items: $input.items, limit: 12}", "bind: {items: $input.items, limit: 0}", "last: $vars.last,", "last: $vars.nope,")),
		"/nodes/0/bind/limit: expected an integer limit from 1 to 100", "/nodes/6/bind/last: reference outside producer scope")
	// A join that must choose between branches names the variable.
	same(t, compile(change(flowControl+parallelBody, "bind: {picked: left},", "")),
		"/nodes/5/bind/picked: concurrent writes require explicit selection")
	same(t, compile(change(flowControl+parallelBody, "picked: left", "picked: missing", "winner: $vars.picked", "winner: $vars.nope")),
		"/nodes/5/bind/picked: selected branch never writes variable", "/nodes/6/bind/winner: reference outside producer scope")
	for range 40 {
		same(t, compile(change(flow, "cases: {skip: skip, stop: stop}", "cases: {skip: 5, stop: 6}")),
			"/nodes/1/bind/cases/skip: "+wrong, "/nodes/1/bind/cases/stop: "+wrong)
	}
}
