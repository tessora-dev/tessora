package compiler

import (
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"
)

const batch043 = "3360a7671e93e526ea1c486edee5263f318af61391c6e551d9fc38119676d298"

var (
	forward043 = strings.Repeat("a", 64)
	undo043    = strings.Repeat("b", 64)
	second043  = strings.Repeat("c", 64)
	other043   = strings.Repeat("d", 64)
)

// chain043 is first (compensated call) → second (call) → done.
var chain043 = "apiVersion: wf/v1\nkind: Workflow\nnamespace: lab\nname: chain\nversion: 1.0.0\nstart: first\nnodes:\n" +
	"- {id: first, kind: call, uses: 'release:" + forward043 + "', bind: {input: $input, compensate: 'release:" + undo043 + "'}, edges: {ok: second}}\n" +
	"- {id: second, kind: call, uses: 'release:" + second043 + "', bind: {input: $input}, edges: {ok: done}}\n" +
	"- {id: done, kind: end, edges: {}, outcome: COMPLETED}\n"

func check043(t *testing.T, name string, old, next *Plan, pairs map[string]string, issues ...string) {
	t.Helper()
	for range 8 {
		got, found := old.UpgradePairs(next)
		if !maps.Equal(got, pairs) {
			t.Fatalf("%s: pairs %v, want %v", name, got, pairs)
		}
		if !slices.Equal(found, issues) {
			t.Fatalf("%s: issues %v, want %v", name, found, issues)
		}
	}
}

func TestPair043Accepts(t *testing.T) {
	src := readBatch(t, "ordered-batch")
	bump := []string{"version: 1.0.0", "version: 1.1.0"}
	old := plan041(t, src)
	with := func(edits ...string) *Plan { return plan041(t, src, append(slices.Clone(bump), edits...)...) }
	replaced := "release:" + other043
	check043(t, "unchanged child", old, with(), map[string]string{batch043: batch043})
	check043(t, "both nodes move together", old, with("release:"+batch043, replaced, "release:"+batch043, replaced), map[string]string{batch043: other043})
	check043(t, "suffix and limits", old, with("outcome: COMPLETED", "outcome: FAILED", "window: 2", "window: 1", "restarts: 1", "restarts: 2", "deadline: 1h", "deadline: 2h"),
		map[string]string{batch043: batch043})
	check043(t, "end binding", old, with("header: $nodes.first.output.result.text, ", ""), map[string]string{batch043: batch043})

	chain := plan041(t, chain043)
	identity := map[string]string{forward043: forward043, undo043: undo043, second043: second043}
	check043(t, "compensation pin kept", chain, plan041(t, chain043, bump...), identity)
	moved := maps.Clone(identity)
	moved[second043] = other043
	check043(t, "one of two children", chain, plan041(t, chain043, append(slices.Clone(bump), second043, other043)...), moved)
	check043(t, "pure node inserted", chain, plan041(t, chain043, append(slices.Clone(bump),
		"edges: {ok: done}}", "edges: {ok: note}}\n- {id: note, kind: task, uses: text.echo@1.0.0, bind: {text: test}, edges: {ok: done}}")...), identity)
}

func TestPair043Rejects(t *testing.T) {
	src := readBatch(t, "ordered-batch")
	bump := []string{"version: 1.0.0", "version: 1.1.0"}
	old := plan041(t, src)
	with := func(edits ...string) *Plan { return plan041(t, src, append(slices.Clone(bump), edits...)...) }
	same := map[string]string{batch043: batch043}
	check043(t, "baseline first", old, plan041(t, src, "release:"+batch043, "release:"+other043), same, "version", "mapping:first")
	check043(t, "one digest, two replacements", old, with("release:"+batch043, "release:"+other043), same, "mapping:first")
	check043(t, "call input", old, with("position: -1", "position: -2"), same, "interface:first")
	check043(t, "call result", old, with("text: {type: string, minLength: 1}", "text: {type: string, minLength: 2}"), same, "interface:first")
	result := []string{"text: {type: string, minLength: 1}", "text: {type: string, minLength: 2}"}
	check043(t, "call and map results", old, with(append(slices.Clone(result), result...)...), same, "interface:batch", "interface:first")
	check043(t, "parent input", old, with("maxItems: 8", "maxItems: 4"), same, "input_schema")

	chain := plan041(t, chain043)
	edit := func(edits ...string) *Plan { return plan041(t, chain043, append(slices.Clone(bump), edits...)...) }
	identity := map[string]string{forward043: forward043, undo043: undo043, second043: second043}
	without := func(keys ...string) map[string]string {
		m := maps.Clone(identity)
		for _, k := range keys {
			delete(m, k)
		}
		return m
	}
	third := "- {id: third, kind: call, uses: 'release:" + other043 + "', bind: {input: $input}, edges: {ok: done}}\n- {id: done,"
	check043(t, "added child", chain, edit("ok: done}}\n- {id: done,", "ok: third}}\n"+third), identity, "added:third")
	check043(t, "removed child", edit("ok: done}}\n- {id: done,", "ok: third}}\n"+third), chain, identity, "version", "removed:third")
	check043(t, "call became a task", chain, edit("kind: call, uses: 'release:"+second043+"', bind: {input: $input}", "kind: task, uses: text.echo@1.0.0, bind: {text: test}"),
		without(second043), "kind:second")
	check043(t, "task became a call", edit("kind: call, uses: 'release:"+second043+"', bind: {input: $input}", "kind: task, uses: text.echo@1.0.0, bind: {text: test}"), chain,
		without(second043), "version", "kind:second")
	check043(t, "compensation pin", chain, edit(undo043, other043), without(undo043), "compensation:first")
	check043(t, "compensation removed", chain, edit(", compensate: 'release:"+undo043+"'", ""), without(undo043), "compensation:first")
	check043(t, "two digests, one replacement", chain, edit(second043, forward043), without(second043), "merge:second")
	check043(t, "handler reused as a child", chain, edit(second043, undo043), without(second043), "merge:second")
	check043(t, "several", chain, edit(undo043, other043, second043, forward043, "ok: done}}\n- {id: done,", "ok: third}}\n"+third), without(undo043, second043),
		"compensation:first", "merge:second", "added:third")
}

func TestPair043Disclosure(t *testing.T) {
	chain := plan041(t, chain043)
	next := plan041(t, chain043, undo043, other043, second043, forward043, "name: chain", "name: renamed")
	_, issues := chain.UpgradePairs(next)
	if len(issues) < 4 {
		t.Fatal(issues)
	}
	code := regexp.MustCompile(`^(workflow|input_schema|variables|readers|version|(added|removed|kind|compensation|interface|mapping|merge):(first|second))$`)
	for _, issue := range issues {
		if !code.MatchString(issue) {
			t.Fatalf("unexpected issue %q", issue)
		}
	}
}

// The executed-prefix rule keeps its own answer for a pair this check admits.
func TestPair043KeepsPrefixRule(t *testing.T) {
	src := readBatch(t, "ordered-batch")
	old := plan041(t, src)
	next := plan041(t, src, "version: 1.0.0", "version: 1.1.0", "release:"+batch043, "release:"+other043, "release:"+batch043, "release:"+other043)
	if _, issues := old.UpgradePairs(next); len(issues) != 0 {
		t.Fatal(issues)
	}
	if got := old.UpgradeIssues(next, "first", map[string]int{"first": 1}); !slices.Contains(got, "capabilities") || !slices.Contains(got, "node:first") {
		t.Fatal(got)
	}
}

func TestSuffix043Scope(t *testing.T) {
	src := strings.Replace(readBatch(t, "ordered-batch"), batch043, forward043, 1)
	old := plan041(t, src)
	next := plan041(t, src, "version: 1.0.0", "version: 1.1.0", batch043, other043)
	pairs, issues := old.UpgradePairs(next)
	if len(issues) != 0 {
		t.Fatal(issues)
	}
	pairs[old.Digest()] = next.Digest()
	visited := map[string]int{"first": 1}
	if got := old.CoordinatedIssues(next, "first", visited, pairs); len(got) != 0 {
		t.Fatal(got)
	}
	if old.CanUpgrade(next, "first", visited) {
		t.Fatal("raw plans changed")
	}
	if len(old.CoordinatedIssues(next, "first", visited, nil)) == 0 {
		t.Fatal("unapproved pin")
	}
	if len(old.CoordinatedIssues(next, "batch", map[string]int{"first": 1, "batch": 1}, pairs)) == 0 {
		t.Fatal("active pin changed")
	}
	if len(old.CoordinatedIssues(next, "first", map[string]int{"first": 1, "batch": 1}, pairs)) == 0 {
		t.Fatal("revisited child")
	}
}
