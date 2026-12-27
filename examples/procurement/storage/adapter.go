// Package storage implements the opt-in procurement ledger and effect protocol.
package storage

import (
	"encoding/json"
	"example.com/tessora/examples/procurement"
	"example.com/tessora/internal/domainpack"
	"example.com/tessora/internal/registry"
	"example.com/tessora/internal/store"
)

type Adapter struct{ Provider procurement.Provider }
type session struct {
	store.EffectHost
	ERP procurement.Provider
}

// Supports is shared by startup validation and runtime binding.
func Supports(p *domainpack.Pack) bool {
	return p.ID() == "procurement" && p.Studio().Version == "1.0.0" && p.Extensions().Has("procurement.purchase")
}

func (a Adapter) Bind(host store.EffectHost) store.EffectSession {
	p := host.Pack()
	if a.Provider == nil || !Supports(p) {
		return nil
	}
	return session{EffectHost: host, ERP: a.Provider}
}

// ValidNativeRelease recognizes only the exact fixture representation
// emitted by newEffectTask. It never contacts the provider.
func (a Adapter) ValidNativeRelease(pack *domainpack.Pack, ns string, graph, lock []byte, digest string) bool {
	if a.Provider == nil || !Supports(pack) {
		return false
	}
	var g struct{ Uses string }
	var pins map[string]string
	if json.Unmarshal(graph, &g) != nil || json.Unmarshal(lock, &pins) != nil || len(pins) != 1 || pins[g.Uses] != digest {
		return false
	}
	for _, kind := range []string{"order", "pay", "cancel", "release"} {
		if (procurement.Intent{Kind: kind}).Capability() != g.Uses {
			continue
		}
		want, e := registry.Digest(nativeGraph(ns, g.Uses))
		got, err := registry.Digest(json.RawMessage(graph))
		return e == nil && err == nil && got == want && want == digest
	}
	return false
}
