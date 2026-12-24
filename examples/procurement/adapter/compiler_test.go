package adapter

import (
	"os"
	"strings"
	"testing"

	"example.com/tessora/examples/procurement/decision"
	"example.com/tessora/internal/compiler"
)

const awardFlow = `
apiVersion: wf/v1
kind: Workflow
name: flow
version: 1.0.0
namespace: lab
start: first
nodes:
- {id: first, kind: decision, uses: procurement.award@1.0.0, bind: {amount: $input.amount, currency: $input.currency}, edges: {ok: route}}
- {id: route, kind: decision, uses: procurement.route@1.0.0, bind: {role: $nodes.first.output.role}, edges: {none: stop, head: check, executive: stop}}
- {id: stop, kind: end, outcome: REJECTED, edges: {}}
- {id: check, kind: call, uses: lab.echo@1.0.0, bind: {text: $nodes.first.output.role}, edges: {ok: done}}
- {id: done, kind: end, outcome: COMPLETED, bind: {role: $nodes.check.output.text}, edges: {}}
`

func TestLegacyReload(t *testing.T) {
	shipment, err := os.ReadFile("../../shipment.yaml")
	if err != nil {
		t.Fatal(err)
	}
	fork, err := os.ReadFile("../../fork.yaml")
	if err != nil {
		t.Fatal(err)
	}
	// Digests measured with the pre-adapter compiler at 1a14993.
	for _, tc := range []struct {
		src    []byte
		digest string
	}{
		{fork, "1ff0b042d98428fccf3ac403071822747c4566fb84c2ff87405ed9d97228ddeb"},
		{shipment, "12c657a7ad9536e4a3391923003c471d1a9cfdd8f719fdaa73338025a2ebdefc"},
		{[]byte(awardFlow), "2edf8c72b7a6ec7e5627dcae22c1abfce48111c26606fe51617fdb994783c1ef"},
	} {
		p, err := Compile(tc.src)
		if err != nil || p.Digest() != tc.digest {
			t.Fatal("digest", p, err)
		}
		q, err := Compile(p.Graph())
		if err != nil || q.Digest() != tc.digest || q.LockDigest() != p.LockDigest() {
			t.Fatal("reload", err)
		}
		if p.Extended() {
			if _, err := compiler.Compile(p.Graph()); err == nil {
				t.Fatal("implicit profile")
			}
		}
	}
}

func TestDecisionBoundary(t *testing.T) {
	p, err := Compile([]byte(awardFlow))
	if err != nil {
		t.Fatal(err)
	}
	for amount, want := range map[string]string{"49999": "none", "50000": "head", "1000000": "executive"} {
		_, out, err := p.Evaluate(decision.Award, map[string]any{"amount": amount, "currency": "TWD"})
		if err != nil || out["role"] != want {
			t.Fatal(amount, out, err)
		}
	}
	if _, _, err := p.Evaluate(decision.Award, map[string]any{"amount": "50000", "currency": "USD"}); err == nil {
		t.Fatal("unsupported currency")
	}
	if _, _, err := p.Evaluate(decision.Supplement, map[string]any{"restricted": false, "software": true, "overrun": false}); err == nil {
		t.Fatal("unlocked table")
	}
	for _, bad := range []string{"true", "$input.software", "$input.unknown"} {
		if _, err := Compile([]byte(strings.Replace(awardFlow, "$input.amount", bad, 1))); err == nil {
			t.Fatal(bad)
		}
	}
}

func TestSupplementContract(t *testing.T) {
	const src = `apiVersion: wf/v1
kind: Workflow
name: supplement
version: v1
namespace: lab
start: check
nodes:
- {id: check, kind: decision, uses: procurement.supplement@1.0.0, bind: {software: $input.software, overrun: false, restricted: true}, edges: {ok: done}}
- {id: done, kind: end, outcome: COMPLETED, bind: {required: $nodes.check.output.roles}, edges: {}}
`
	p, err := Compile([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if p.AcceptsStart(map[string]any{"software": "true"}) || !p.AcceptsStart(map[string]any{"software": false}) {
		t.Fatal("boolean input")
	}
	_, out, err := p.Evaluate(decision.Supplement, map[string]any{"software": true, "overrun": false, "restricted": true})
	if err != nil || strings.Join(out["roles"].([]string), ",") != "privacy,legal" {
		t.Fatal(out, err)
	}
	for _, bad := range []string{strings.Replace(src, "output.roles", "output.role", 1), strings.Replace(src, "overrun: false", "overrun: 'false'", 1)} {
		if _, err := Compile([]byte(bad)); err == nil {
			t.Fatal("invalid supplement")
		}
	}
}
