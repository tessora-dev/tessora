package pack

import (
	"testing"

	"example.com/tessora/examples"
	"example.com/tessora/internal/domainpack"
	"example.com/tessora/internal/registry"
)

func TestAgentTrust(t *testing.T) {
	b, err := examples.Manifests.ReadFile("agents.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, pin := range []string{"", "00" + AgentDigest[2:]} {
		if _, err = registry.VerifyAgents(b, agentKey, agentSignature, registry.Package{Digest: pin}); err == nil {
			t.Fatal("trusted missing or incorrect digest")
		}
	}
	if _, err = registry.VerifyAgents(append(b, ' '), agentKey, agentSignature, registry.Package{Digest: AgentDigest}); err == nil {
		t.Fatal("changed bundle trusted")
	}
	if _, err = registry.VerifyAgents(b, agentKey, "00"+agentSignature[2:], registry.Package{Digest: AgentDigest}); err == nil {
		t.Fatal("trusted bad signature on original bytes")
	}
	app, err := New()
	if err != nil {
		t.Fatal(err)
	}
	cat, err := app.Agents()
	if err != nil {
		t.Fatal(err)
	}
	review := cat["procurement.review@1.0.0"]
	if review.Inputs.Validate(map[string]any{"warranty": "yes", "request": "none"}) == nil || review.Outputs.Validate(map[string]any{"result": "ok", "tool": "report.write", "namespace": "lab", "reasoning": "private"}) == nil {
		t.Fatal("accepted invalid agent contract")
	}
}

func TestSelectedAgentPackages(t *testing.T) {
	app, err := New()
	if err != nil {
		t.Fatal(err)
	}
	digest, err := app.AgentDigest()
	if err != nil || digest != AgentDigest {
		t.Fatal("wrong agent identity", err)
	}
	pkgs, err := app.Packages()
	if err != nil || len(pkgs) != 2 || pkgs[1].Digest != AgentDigest || len(pkgs[1].Manifests) != 2 {
		t.Fatal("missing signed package", err)
	}
	cat, err := app.Agents()
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range pkgs[1].Manifests {
		name := m["name"].(string) + "@" + m["version"].(string)
		if cat[name].Digest != AgentDigest {
			t.Fatal(name)
		}
		delete(cat, name)
		m["name"] = "changed"
	}
	fresh, err := app.Agents()
	if err != nil || len(fresh) != 2 {
		t.Fatal("shared mutable index", err)
	}
	pkgs, err = app.Packages()
	if err != nil || pkgs[1].Manifests[0]["name"] == "changed" {
		t.Fatal("shared mutable manifests", err)
	}
	disabled := app.WithExtensions(domainpack.Extensions{})
	if _, err = disabled.Agents(); err == nil {
		t.Fatal("disabled agents")
	}
	if pkgs, err = disabled.Packages(); err != nil || len(pkgs) != 1 {
		t.Fatal("disabled package visible", err)
	}
}
