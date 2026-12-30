package compiler

import (
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
)

const parcel041 = `apiVersion: wf/v1
kind: Workflow
namespace: lab
name: parcel
version: 1.0.0
start: arrival
nodes:
- {id: arrival, kind: wait, correlate: poId, deadline: P1D, bind: {poId: $input.poId}, edges: {received: note, timeout: late}}
- {id: note, kind: task, uses: text.echo@1.0.0, bind: {text: $input.text}, edges: {ok: done}}
- {id: done, kind: end, outcome: COMPLETED, edges: {}}
- {id: late, kind: end, outcome: FAILED, edges: {}}
`

func plan041(t *testing.T, src string, edits ...string) *Plan {
	t.Helper()
	return profile041(t, Profile{}, src, edits...)
}

// signal041 compiles under a fixed application profile with one
// subscription and one approval contract.
func signal041(t *testing.T, edits ...string) *Plan {
	t.Helper()
	return profile041(t, Profile{
		Inputs:       Ports{"poId": "string", "text": "string"},
		Assignments:  map[string]Contract{"buyer": {Inputs: Ports{"poId": "string"}, Outcomes: []string{"approve"}}},
		Correlations: map[string]Contract{"poId": {Inputs: Ports{"poId": "string"}, Outcomes: []string{"received", "timeout"}}},
	}, parcel041, edits...)
}

func profile041(t *testing.T, profile Profile, src string, edits ...string) *Plan {
	t.Helper()
	if len(edits)%2 != 0 {
		t.Fatal("unpaired edit")
	}
	for i := 0; i < len(edits); i += 2 {
		next := strings.Replace(src, edits[i], edits[i+1], 1)
		if next == src {
			t.Fatalf("edit %q did not apply", edits[i])
		}
		src = next
	}
	p, e := CompileWithProfile([]byte(src), profile)
	if e != nil {
		t.Fatal(e)
	}
	return p
}

// The 0.40.0 first-issue rule, kept verbatim as the compatibility oracle.
func firstIssue040(p, next *Plan, wait string, visited map[string]int) string {
	var a, b struct{ Name, Version string }
	if p.Namespace() != next.Namespace() || p.start != next.start || json.Unmarshal(p.graph, &a) != nil || json.Unmarshal(next.graph, &b) != nil || a.Name != b.Name {
		return "workflow"
	}
	if !reflect.DeepEqual(p.data, next.data) || !reflect.DeepEqual(p.required, next.required) {
		return "input_schema"
	}
	if !reflect.DeepEqual(p.variables, next.variables) {
		return "variables"
	}
	w := p.Node(wait)
	if visited[wait] != 1 {
		return "reentry:" + wait
	}
	if w.Kind == "wait" {
		if !p.Segmentable() || !next.Segmentable() {
			return "subscription"
		}
	} else if !w.Control || (w.Kind != "call" && w.Kind != "map") {
		return "barrier:" + wait
	}
	if w.Control {
		if !maps.Equal(p.lock, next.lock) {
			return "capabilities"
		}
		for _, plan := range []*Plan{p, next} {
			for _, id := range slices.Sorted(maps.Keys(plan.nodes)) {
				n := plan.Node(id)
				if id == wait || (n.Kind != "human" && n.Kind != "call" && n.Kind != "map" && n.Kind != "wait") {
					continue
				}
				x, y := p.Node(id), next.Node(id)
				x.Path, y.Path = "", ""
				if !reflect.DeepEqual(x, y) {
					return "boundary:" + id
				}
			}
		}
	}
	if !p.permitsReaders(next) {
		return "readers"
	}
	x, ok := releaseVersion(a.Version)
	y, valid := releaseVersion(b.Version)
	if !ok || !valid || x == y {
		return "version"
	}
	for i := range x {
		if y[i] < x[i] {
			return "version"
		}
		if y[i] > x[i] {
			break
		}
	}
	for _, id := range slices.Sorted(maps.Keys(visited)) {
		before, after := p.Node(id), next.Node(id)
		before.Path, after.Path = "", ""
		if id == wait {
			if len(before.Edges) != len(after.Edges) {
				return "node:" + id
			}
			for label := range before.Edges {
				if after.Edges[label] == "" {
					return "node:" + id
				}
			}
			before.Edges, after.Edges = nil, nil
		}
		if !reflect.DeepEqual(p.links[id], next.links[id]) || before.ID == "" || !reflect.DeepEqual(before, after) || p.lock[before.Uses] != next.lock[after.Uses] {
			return "node:" + id
		}
	}
	seen := map[string]bool{}
	var fresh func(string) bool
	fresh = func(id string) bool {
		if visited[id] != 0 {
			return false
		}
		if seen[id] {
			return true
		}
		seen[id] = true
		for _, to := range next.nodes[id].Edges {
			if !fresh(to) {
				return false
			}
		}
		return true
	}
	for _, to := range next.nodes[wait].Edges {
		if !fresh(to) {
			return "prefix_reentry"
		}
	}
	return ""
}

// check041 asserts the full list and the three public views of it.
func check041(t *testing.T, name string, p, next *Plan, wait string, visited map[string]int, want []string) {
	t.Helper()
	got := p.UpgradeIssues(next, wait, visited)
	if !slices.Equal(got, want) {
		t.Errorf("%s: issues %q, want %q", name, got, want)
	}
	for range 8 {
		if again := p.UpgradeIssues(next, wait, visited); !slices.Equal(again, got) {
			t.Fatalf("%s: unstable order %q then %q", name, got, again)
		}
	}
	unique := slices.Clone(got)
	slices.Sort(unique)
	if len(slices.Compact(unique)) != len(got) {
		t.Errorf("%s: repeated issue in %q", name, got)
	}
	first := firstIssue040(p, next, wait, visited)
	if p.UpgradeIssue(next, wait, visited) != first || p.CanUpgrade(next, wait, visited) != (first == "") {
		t.Errorf("%s: first issue %q, 0.40.0 rule %q", name, p.UpgradeIssue(next, wait, visited), first)
	}
	if (len(got) == 0) != (first == "") || len(got) > 0 && got[0] != first {
		t.Errorf("%s: list %q disagrees with first issue %q", name, got, first)
	}
}

func TestUpgrade041Suffix(t *testing.T) {
	batch := readBatch(t, "ordered-batch")
	old := plan041(t, batch)
	atCall, atMap := map[string]int{"first": 1}, map[string]int{"first": 1, "batch": 1}
	for _, tc := range []struct {
		name, wait string
		visited    map[string]int
		edits      []string
	}{
		{"minor version", "first", atCall, []string{"version: 1.0.0", "version: 1.1.0"}},
		{"summary binding", "first", atCall, []string{"version: 1.0.0", "version: 2.0.0", "header: $nodes.first.output.result.text, ", ""}},
		{"renamed successor", "batch", atMap, []string{"version: 1.0.0", "version: 1.0.1", "edges: {ok: finish}", "edges: {ok: closing}", "id: finish", "id: closing"}},
		{"suffix outcome", "batch", atMap, []string{"version: 1.0.0", "version: 1.1.0", "outcome: COMPLETED", "outcome: REJECTED"}},
	} {
		next := plan041(t, batch, tc.edits...)
		if next.Digest() == old.Digest() {
			t.Fatalf("%s: unchanged plan", tc.name)
		}
		check041(t, tc.name, old, next, tc.wait, tc.visited, nil)
		if got := old.UpgradeIssues(next, tc.wait, tc.visited); got != nil {
			t.Errorf("%s: compatible plan returned %#v", tc.name, got)
		}
	}

	wait := signal041(t)
	next := signal041(t, "version: 1.0.0", "version: 1.2.0", "outcome: COMPLETED", "outcome: REJECTED")
	check041(t, "signal suffix", wait, next, "arrival", map[string]int{"arrival": 1}, nil)
}

func TestUpgrade041Multiple(t *testing.T) {
	batch := readBatch(t, "ordered-batch")
	old := plan041(t, batch)
	atCall, atMap := map[string]int{"first": 1}, map[string]int{"first": 1, "batch": 1}
	other := "release:" + strings.Repeat("ab", 32)
	for _, tc := range []struct {
		name, wait string
		visited    map[string]int
		edits      []string
		want       []string
	}{
		{"same version", "first", atCall, nil, []string{"version"}},
		{"lower version", "first", atCall, []string{"version: 1.0.0", "version: 0.9.0"}, []string{"version"}},
		{"input and node", "first", atCall,
			[]string{"version: 1.0.0", "version: 1.1.0", "maxItems: 8", "maxItems: 7", "limit: 8", "limit: 7", "input: {text: begin", "input: {text: start"},
			[]string{"input_schema", "boundary:batch", "node:first"}},
		{"identity, variables and version", "first", atCall,
			[]string{"name: ordered_batch", "name: other_batch", "vars: {}", "vars: {seen: 0}", "window: 2", "window: 1"},
			[]string{"workflow", "variables", "boundary:batch", "version"}},
		{"both boundaries at the map", "batch", atMap,
			[]string{"version: 1.0.0", "version: 1.0.1", "deadline: 1h", "deadline: 2h", "window: 2", "window: 1"},
			[]string{"boundary:first", "node:batch", "node:first"}},
		{"repeated and unknown visits", "batch", map[string]int{"first": 1, "batch": 2, "zeta": 1, "alpha": 3},
			[]string{"version: 1.0.0", "version: 1.1.0"},
			[]string{"reentry:batch", "node:alpha", "node:zeta"}},
		{"end is no barrier", "finish", map[string]int{"first": 1, "batch": 1, "finish": 1},
			[]string{"version: 1.0.0", "version: 1.1.0", "outcome: COMPLETED", "outcome: REJECTED"},
			[]string{"barrier:finish", "node:finish"}},
		{"changed pin", "batch", atMap,
			[]string{"version: 1.0.0", "version: 1.1.0", "release:3360a7671e93e526ea1c486edee5263f318af61391c6e551d9fc38119676d298", other},
			[]string{"capabilities", "boundary:first", "node:first"}},
	} {
		check041(t, tc.name, old, plan041(t, batch, tc.edits...), tc.wait, tc.visited, tc.want)
	}

	wait := signal041(t)
	visited := map[string]int{"arrival": 1}
	for _, tc := range []struct {
		name  string
		edits []string
		want  []string
	}{
		{"approval after a signal", []string{"kind: task, uses: text.echo@1.0.0, bind: {text: $input.text}, edges: {ok: done}", "kind: human, assign: buyer, bind: {poId: $input.poId}, edges: {approve: done}"},
			[]string{"input_schema", "subscription", "version"}},
		{"changed deadline", []string{"version: 1.0.0", "version: 1.1.0", "deadline: P1D", "deadline: P2D"},
			[]string{"node:arrival"}},
		{"other namespace", []string{"namespace: lab", "namespace: yard"},
			[]string{"workflow", "version"}},
	} {
		check041(t, tc.name, wait, signal041(t, tc.edits...), "arrival", visited, tc.want)
	}
	check041(t, "suffix returns to the prefix", wait, signal041(t, "version: 1.0.0", "version: 1.1.0"), "arrival", map[string]int{"arrival": 1, "note": 1, "late": 1},
		[]string{"prefix_reentry"})
}

// Issues name contracts and node IDs. Values from either plan stay out.
func TestUpgrade041Disclosure(t *testing.T) {
	batch := readBatch(t, "ordered-batch")
	old := plan041(t, batch)
	next := plan041(t, batch, "name: ordered_batch", "name: private_batch", "version: 1.0.0", "version: 0.0.7", "namespace: lab", "namespace: vault",
		"vars: {}", "vars: {secret: classified}", "input: {text: begin", "input: {text: confidential", "maxItems: 8", "maxItems: 5",
		"release:3360a7671e93e526ea1c486edee5263f318af61391c6e551d9fc38119676d298", "release:"+strings.Repeat("cd", 32))
	got := old.UpgradeIssues(next, "batch", map[string]int{"first": 1, "batch": 1})
	want := []string{"workflow", "input_schema", "variables", "capabilities", "boundary:first", "version", "node:first"}
	if !slices.Equal(got, want) {
		t.Fatalf("issues %q, want %q", got, want)
	}
	codes := []string{"workflow", "input_schema", "variables", "subscription", "capabilities", "readers", "version", "prefix_reentry"}
	for _, issue := range got {
		kind, id, scoped := strings.Cut(issue, ":")
		if !scoped {
			if !slices.Contains(codes, issue) {
				t.Errorf("unknown code %q", issue)
			}
			continue
		}
		if !slices.Contains([]string{"reentry", "barrier", "boundary", "node"}, kind) || old.Node(id).ID != id {
			t.Errorf("issue %q is not a node reference", issue)
		}
	}
	for _, private := range []string{"private_batch", "vault", "classified", "confidential", "0.0.7", "cdcd", "3360a7", "begin"} {
		if strings.Contains(strings.Join(got, "\n"), private) {
			t.Errorf("issue list discloses %q", private)
		}
	}
}
