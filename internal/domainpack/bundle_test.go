package domainpack

import (
	"os"
	"strings"
	"testing"

	"example.com/tessora/internal/compiler"
	"example.com/tessora/sdk/go/pack"
)

func TestIsolatedTaskCatalog(t *testing.T) {
	first := pack.Task{Uses: "inspection.check@1.0.0", Effect: "pure", Inputs: pack.Ports{"asset": "string", "defect": "boolean"}, Outputs: pack.Ports{"asset": "string", "hold": "boolean"}}
	second := first
	second.Uses = "inspection.verify@1.0.0"
	bundle := pack.Bundle{API: pack.Version, Editions: []pack.Edition{{Identity: pack.Identity{ID: "inspection", Version: "1.0.0", Title: "Inspection"}, Tasks: []pack.Task{first, second}}}}
	raw, e := bundle.Encode()
	if e != nil {
		t.Fatal(e)
	}
	catalog, e := FromBundle(raw, pack.Pin(raw))
	if e != nil {
		t.Fatal(e)
	}
	p, e := catalog.Load("inspection")
	if e != nil || len(p.Studio().Suggestions) != 0 || len(p.Extensions()) != 0 || p.Pool("unknown") != "" {
		t.Fatal(e)
	}
	if _, ok := p.Proposal("request"); ok {
		t.Fatal("unexpected UI")
	}
	graph, e := os.ReadFile("../../examples/inspection/check.yaml")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = compiler.Compile(graph); e == nil {
		t.Fatal("global catalog changed")
	}
	source := strings.Replace(string(graph), "edges: {ok: done}", `edges: {ok: again}
- id: again
  kind: task
  uses: inspection.verify@1.0.0
  bind: {asset: "$nodes.verify.output.asset", defect: "$nodes.verify.output.hold"}
  edges: {ok: done}`, 1)
	plan, e := p.Compile([]byte(source))
	if e != nil {
		t.Fatal(e)
	}
	if !plan.AcceptsStart(map[string]any{"asset": "x", "defect": false}) {
		t.Fatal("valid")
	}
	for _, input := range []map[string]any{{"asset": "", "defect": true}, {"asset": "x", "defect": "true"}, {"asset": "x", "defect": true, "actor": "admin"}} {
		if plan.AcceptsStart(input) {
			t.Fatal("invalid input")
		}
	}
	for _, pair := range [][2]string{{"output.hold", "output.asset"}, {"$input.asset", "$input.defect"}, {"$input.asset", "$input.caseId"}, {"$input.asset", "$input."}, {"inspection.check", "inspection.missing"}, {"inspection.check", "procurement.check"}, {"$input.asset", "$input.item.x"}} {
		if _, e = p.Compile([]byte(strings.Replace(source, pair[0], pair[1], 1))); e == nil {
			t.Fatal("accepted", pair)
		}
	}
}
