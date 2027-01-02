package compiler

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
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
			"INVALID_SCHEMA save /nodes/5/bind",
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
