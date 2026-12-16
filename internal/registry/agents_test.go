package registry

import (
	"testing"

	"example.com/tessora/examples"
)

func TestAgentTrust(t *testing.T) {
	b, err := examples.Manifests.ReadFile("agents.json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = verifyAgents(append(b, ' ')); err == nil {
		t.Fatal("changed bundle trusted")
	}
	cat, err := Agents()
	if err != nil {
		t.Fatal(err)
	}
	review := cat["procurement.review@1.0.0"]
	if review.Inputs.Validate(map[string]any{"warranty": "yes", "request": "none"}) == nil || review.Outputs.Validate(map[string]any{"result": "ok", "tool": "report.write", "namespace": "lab", "reasoning": "private"}) == nil {
		t.Fatal("accepted invalid agent contract")
	}
}
