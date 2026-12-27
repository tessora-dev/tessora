package domainpack

import (
	"errors"
	"sync"

	"example.com/tessora/internal/registry"
)

type AgentLoader func() (*registry.AgentBundle, error)

func (p *Pack) WithAgents(load AgentLoader) *Pack {
	configured := *p
	// Pin one verification result for discovery, admission and execution.
	if load != nil {
		load = sync.OnceValues(load)
	}
	configured.agents = load
	return &configured
}

func (p *Pack) agentBundle() (*registry.AgentBundle, error) {
	if p == nil || !p.extensions.Has("agent.catalog") || p.agents == nil {
		return nil, errors.New("agent catalog unavailable")
	}
	bundle, err := p.agents()
	if err != nil {
		return nil, err
	}
	if bundle.Empty() || bundle.Digest() == "" {
		return nil, errors.New("empty agent catalog")
	}
	return bundle, nil
}

func (p *Pack) AgentDigest() (string, error) {
	bundle, err := p.agentBundle()
	if err != nil {
		return "", err
	}
	return bundle.Digest(), nil
}

func (p *Pack) Agents() (map[string]registry.Capability, error) {
	bundle, err := p.agentBundle()
	if err != nil {
		return nil, err
	}
	return bundle.Capabilities(), nil
}

// Packages keeps M1 available even when no application is selected.
func (p *Pack) Packages() ([]registry.Package, error) {
	text, err := registry.TextPackage()
	if err != nil {
		return nil, err
	}
	if !p.Extensions().Has("agent.catalog") {
		return []registry.Package{text}, nil
	}
	bundle, err := p.agentBundle()
	if err != nil {
		return nil, err
	}
	pkg, err := bundle.Package()
	if err != nil {
		return nil, err
	}
	return []registry.Package{text, pkg}, nil
}
