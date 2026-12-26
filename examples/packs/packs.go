// Package packs is the composition root for the bundled lab applications.
// Only the host chooses a factory. No workflow or browser can register code.
package packs

import (
	maintenance "example.com/tessora/examples/maintenance/pack"
	procurement "example.com/tessora/examples/procurement/pack"
	"example.com/tessora/internal/domainpack"
)

func Catalog() (*domainpack.Catalog, error) {
	return domainpack.NewEditions([]domainpack.Factory{procurement.New, maintenance.New}, maintenance.NewV11, maintenance.NewV12)
}

func Load(name string) (*domainpack.Pack, error) {
	catalog, err := Catalog()
	if err != nil {
		return nil, err
	}
	return catalog.Load(name)
}
