package domainpack

import (
	"testing"

	"example.com/tessora/internal/registry"
)

func TestAgentCatalogRequiresBinding(t *testing.T) {
	text, err := registry.TextDigest()
	if err != nil {
		t.Fatal(err)
	}
	unbound := new(Pack).WithExtensions(Extensions{"agent.catalog": true})
	for _, p := range []*Pack{nil, {}, unbound, unbound.WithAgents(func() (*registry.AgentBundle, error) { return nil, nil }), unbound.WithAgents(func() (*registry.AgentBundle, error) { return new(registry.AgentBundle), nil })} {
		if d, err := p.AgentDigest(); err == nil || d != "" {
			t.Fatal("unbound digest")
		}
		if c, err := p.Agents(); err == nil || c != nil {
			t.Fatal("unbound agents")
		}
		pkgs, err := p.Packages()
		if p.Extensions().Has("agent.catalog") {
			if err == nil || pkgs != nil {
				t.Fatal("accepted broken binding")
			}
		} else if err != nil || len(pkgs) != 1 || len(pkgs[0].Manifests) != 2 || pkgs[0].Digest != text {
			t.Fatal("invalid base catalog", err)
		}
	}
}
