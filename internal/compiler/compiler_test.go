package compiler

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
)

func fixture(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("../../examples/fork.yaml")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestT01(t *testing.T) {
	src := fixture(t)
	a, err := Compile([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if a.Len() != 5 || len(a.Lock()) != 2 {
		t.Fatal(a)
	}
	// ADR-04 coordinates are kept in a separate file.
	layout := t.TempDir() + "/fork.layout.json"
	for i, coords := range []string{`{"split":[1,2]}`, `{"split":[50,20]}`} {
		if err := os.WriteFile(layout, []byte(coords), 0600); err != nil {
			t.Fatal(err)
		}
		if i == 1 {
			src = src[:strings.Index(src, "- id: split")] + src[strings.Index(src, "- id: count"):] + src[strings.Index(src, "- id: split"):strings.Index(src, "- id: count")]
		}
		b, err := Compile([]byte(src))
		if err != nil || b.Digest() != a.Digest() || b.LockDigest() != a.LockDigest() {
			t.Fatal(err, b)
		}
	}
}

func TestT02(t *testing.T) {
	for _, tc := range []struct{ old, new, node, path, code string }{
		{"count.output.length", "count.output.price", "done", "/nodes/4/bind/length", "UNKNOWN_PORT"},
		{"ok: done", "ok: absent", "both", "/nodes/3/edges/ok", "INVALID_SCHEMA"},
		{"    left: count\n", "", "split", "/nodes/0/edges", "INVALID_SCHEMA"},
		{"right: echo", "right: count", "split", "/nodes/0/edges/right", "INVALID_SCHEMA"},
		{"ok: both", "ok: done", "count", "/nodes/1/edges/ok", "INVALID_SCHEMA"},
		{"ok: both", "ok: count", "count", "/nodes/1/edges/ok", "INVALID_SCHEMA"},
		{"pair: both", "pair: count", "split", "/nodes/0/pair", "INVALID_SCHEMA"},
		{"$input.text", "$nodes.echo.output.text", "count", "/nodes/1/bind/text", "PATH_UNAVAILABLE"},
		{"$input.text", "null", "count", "/nodes/1/bind/text", "INVALID_SCHEMA"},
		{"$input.text", "$input.price", "count", "/nodes/1/bind/text", "UNKNOWN_PORT"},
		{"text: $input", "price: $input", "count", "/nodes/1/bind/price", "UNKNOWN_PORT"},
		{"length@1", "length@2", "count", "/nodes/1/uses", "UNRESOLVED_CAPABILITY"},
		{"kind: task", "kind: agent", "count", "/nodes/1/kind", "INVALID_SCHEMA"},
		{"kind: task", "kind: task\n  other: true", "count", "/nodes/1/other", "INVALID_SCHEMA"},
		{"kind: task", "kind: task\n  kind: task", "count", "/nodes/1/kind", "INVALID_SCHEMA"},
	} {
		t.Run(tc.new, func(t *testing.T) {
			_, err := Compile([]byte(strings.Replace(fixture(t), tc.old, tc.new, 1)))
			var d *Diagnostic
			if !errors.As(err, &d) || d.Node != tc.node || d.Pointer != tc.path || d.Code != tc.code {
				t.Fatalf("got %v want %+v", err, tc)
			}
		})
	}
}

func TestRejectUnsafeSources(t *testing.T) {
	for _, src := range []string{fixture(t) + "---\n{}", fixture(t) + "\xff", strings.Repeat(" ", 1<<20+1), strings.Replace(fixture(t), "lab", "!custom lab", 1), strings.Replace(fixture(t), "lab", "&a lab", 1), strings.Replace(fixture(t), "$input.text", ".inf", 1)} {
		if _, err := Compile([]byte(src)); err == nil {
			t.Fatal("accepted invalid source")
		}
	}
}

func TestLimits(t *testing.T) {
	branches := ""
	for i := range 65 {
		branches += fmt.Sprintf("    b%d: count\n", i)
	}
	for _, tc := range []struct{ src, path string }{
		{strings.Repeat(" ", MaxSource+1), ""},
		{"nodes: [" + strings.Repeat("{},", 513) + "]", "/nodes"},
		{strings.Replace(fixture(t), "    left: count\n", branches, 1), "/nodes/0/edges"},
	} {
		_, err := Compile([]byte(tc.src))
		var d *Diagnostic
		if !errors.As(err, &d) || d.Code != "LIMIT_EXCEEDED" || d.Pointer != tc.path {
			t.Fatal(err)
		}
	}
}

func TestSerialBindingsAndImmutablePlan(t *testing.T) {
	const src = `apiVersion: wf/v1
kind: Workflow
namespace: lab
name: serial
version: v1
start: a
nodes:
- {id: a, kind: task, uses: text.echo@1.0.0, bind: {text: $$x}, edges: {ok: b}}
- {id: b, kind: task, uses: text.length@1.0.0, bind: {text: $nodes.a.output.text}, edges: {ok: done}}
- {id: done, kind: end, edges: {}, outcome: COMPLETED, bind: {array: [1, 2]}}
`
	p, err := Compile([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	n := p.Node("done")
	n.Bind["array"].([]any)[0] = false
	if p.Node("done").Bind["array"].([]any)[0] != float64(1) {
		t.Fatal("mutable IR")
	}
	for _, bad := range []string{
		strings.ReplaceAll(strings.Replace(src, "text.echo", "text.length", 1), "a.output.text", "a.output.length"),
		strings.Replace(src, "start: a", "start: b", 1),
		strings.Replace(src, "id: b", "id: a", 1),
		strings.Replace(src, "outcome: COMPLETED", "outcome: RUNNING", 1),
	} {
		if _, err := Compile([]byte(bad)); err == nil {
			t.Fatal("invalid serial flow accepted")
		}
	}
}
