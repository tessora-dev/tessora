package studio

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"

	"example.com/tessora/internal/compiler"
)

func TestOrderedOperations(t *testing.T) {
	b, err := os.ReadFile("../../examples/fork.yaml")
	if err != nil {
		t.Fatal(err)
	}
	base, err := compiler.Compile(b)
	if err != nil {
		t.Fatal(err)
	}
	var g Object
	if err = json.Unmarshal(base.Graph(), &g); err != nil {
		t.Fatal(err)
	}
	plan, _, err := Candidate(g, []Operation{
		{Op: "addNode", Node: Object{"id": "second", "kind": "task", "uses": "text.echo@1.0.0", "edges": Object{"ok": "both"}, "bind": Object{"text": "$input.text"}}},
		{Op: "setBinding", ID: "done", Field: "text", Value: "$nodes.second.output.text"},
		{Op: "redirectEdge", Source: "split", Outcome: "right", OldTarget: "echo", Target: "second"},
		{Op: "removeNode", ID: "echo"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if plan.Node("split").Edges["right"] != "second" || plan.Digest() == base.Digest() {
		t.Fatal("replacement failed")
	}
	if _, _, err = Candidate(g, []Operation{{Op: "redirectEdge", Source: "split", Outcome: "right", OldTarget: "echo", Target: "count"}}); err == nil {
		t.Fatal("accepted stale target")
	}
}
func TestImportBlocking(t *testing.T) {
	for code, src := range map[string]string{
		"INVALID_N8N":                    "{",
		"UNBOUNDED_LOOP":                 `{"nodes":[{"name":"n","type":"n8n-nodes-base.if"}],"connections":{"n":{"main":[[{"node":"n","type":"main","index":0}]]}}}`,
		"DESTINATION_NOT_APPROVED":       `{"nodes":[{"type":"n8n-nodes-base.httpRequest","parameters":{"url":"https://private.invalid"}}]}`,
		"AMBIGUOUS_ITEM_OR_BRANCH_ORDER": `{"nodes":[{"name":"n","type":"n8n-nodes-base.webhook"}],"connections":{"n":{"main":[[{"node":"n","type":"main","index":1}]]}}}`,
	} {
		g, _, ev := Import("n8n", src)
		raw, _ := json.Marshal(ev)
		if !bytes.Contains(raw, []byte(code)) || bytes.Contains(raw, []byte("private.invalid")) {
			t.Fatal(code)
		}
		if _, _, err := Candidate(g, nil); err == nil {
			t.Fatal("compiled inert fragment")
		}
	}
}
