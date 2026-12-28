package compiler

import (
	"os"
	"strings"
	"testing"

	"example.com/tessora/internal/kernel"
)

func readBatch(t *testing.T, name string) string {
	t.Helper()
	raw, err := os.ReadFile("../../examples/" + name + ".yaml")
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestCompositionContract(t *testing.T) {
	leaf, e := Compile([]byte(readBatch(t, "echo-row")))
	if e != nil {
		t.Fatal(e)
	}
	p, e := Compile([]byte(readBatch(t, "ordered-batch")))
	if e != nil {
		t.Fatal(e)
	}
	if !p.AcceptsChild(leaf) || p.Dependencies()[leaf.Digest()] != 17 || p.Segmentable() || !leaf.RestartableLeaf() || p.RestartableLeaf() {
		t.Fatal("incorrect bounds or capability")
	}
	node := p.Node("batch")
	node.Project["text"] = "$input.actor"
	if p.Step("batch").Project["text"] != "$item.label" {
		t.Fatal("mutable projection")
	}
	round, e := Compile(p.Graph())
	if e != nil || round.Digest() != p.Digest() || !round.AcceptsChild(leaf) {
		t.Fatal(e)
	}
	if !p.ValidChildOutput("batch", kernel.Object{"text": "ok", "position": float64(2)}) || p.ValidChildOutput("batch", kernel.Object{"text": "bad", "position": true}) {
		t.Fatal("incorrect output contract")
	}
}

func TestCompositionReject(t *testing.T) {
	src := readBatch(t, "ordered-batch")
	for _, pair := range [][2]string{
		{"input: {text:", "compensate: release:3360a7671e93e526ea1c486edee5263f318af61391c6e551d9fc38119676d298\n    input: {text:"},
		{"window: 2", "window: 0"}, {"limit: 8", "limit: 7"}, {"restarts: 1", "restarts: 4"},
		{"maxItems: 8, ", ""}, {"$item.label", "$item.unknown"}, {"$index", "$index.bad"}, {"$index", "$execution.actor"},
		{"$item.label", "$nodes.batch.output.result"}, {"$input.rows", "$item"}, {"output.results", "output.unknown"},
		{"position: $index", "caseId: $index"}, {"position: -1", "revision: 1"}, {"returns:", "fake:"},
		{"input: {text:", "items: [], input: {text:"}, {"kind: call", "kind: human"},
		{"text: {type: string, minLength: 1}", "text: {type: artifact}"},
		{"label: {type: string, minLength: 1}", "label: {type: artifact}"},
		{"type: string, minLength: 1}, position:", "type: string, default: x}, position:"},
		{"$item.label", "$vars.missing"}, {"$item.label", "$input.rows.bad"},
		{"release:", "latest:"}, {"release:3360a7671e93e526ea1c486edee5263f318af61391c6e551d9fc38119676d298", "lab.echo@1.0.0"},
	} {
		bad := strings.Replace(src, pair[0], pair[1], 1)
		if bad == src {
			t.Fatal(pair)
		}
		if _, e := Compile([]byte(bad)); e == nil {
			t.Errorf("accepted %v", pair)
		}
	}
}

func TestCompositionProjection(t *testing.T) {
	r := reducerFor(t, readBatch(t, "ordered-batch"))
	rows := []any{kernel.Object{"label": "alpha"}, kernel.Object{"label": "beta"}}
	s, e := r.Start(kernel.Object{"rows": rows})
	if e != nil || s.Status != "WAITING" {
		t.Fatal(e, s.Status)
	}
	v := s.Visits[s.Pending]
	if v.Input["input"].(kernel.Object)["text"] != "begin" {
		t.Fatal(v)
	}
	next, e := r.Resume(s, v.ID, "ok", kernel.Object{"result": kernel.Object{"text": "begin", "position": float64(-1)}})
	if e != nil || next.Status != "WAITING" {
		t.Fatal(e, next.Status)
	}
	rows[0].(kernel.Object)["label"] = "changed"
	frozen := next.Visits[next.Pending].Input["items"].([]any)
	if frozen[0].(kernel.Object)["text"] != "alpha" || frozen[1].(kernel.Object)["position"] != float64(1) {
		t.Fatal(frozen)
	}
}
