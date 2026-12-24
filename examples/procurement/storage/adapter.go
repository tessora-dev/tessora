// Package storage implements the opt-in procurement ledger and effect protocol.
package storage

import (
	"example.com/tessora/examples/procurement"
	"example.com/tessora/internal/domainpack"
	"example.com/tessora/internal/store"
)

type Adapter struct{ Provider procurement.Provider }
type session struct {
	store.EffectHost
	ERP procurement.Provider
}

// Supports is shared by startup validation and runtime binding.
func Supports(p *domainpack.Pack) bool {
	return p.ID() == "procurement" && p.Studio().Version == "1.0.0" && p.Extensions().Purchasing
}

func (a Adapter) Bind(host store.EffectHost) store.EffectSession {
	p := host.Pack()
	if a.Provider == nil || !Supports(p) {
		return nil
	}
	return session{EffectHost: host, ERP: a.Provider}
}
