// Package packs is the composition root for the bundled lab applications.
// Only the host chooses a factory. No workflow or browser can register code.
package packs

import (
	"errors"
	maintenance "example.com/tessora/examples/maintenance/pack"
	procurement "example.com/tessora/examples/procurement/pack"
	"example.com/tessora/internal/domainpack"
	"os"
)

func Catalog() (*domainpack.Catalog, error) {
	path, pin := os.Getenv("TESSORA_PACK_FILE"), os.Getenv("TESSORA_PACK_SHA256")
	if path != "" || pin != "" {
		if path == "" || pin == "" {
			return nil, errors.New("both pack file and pin required")
		}
		catalog, err := domainpack.OpenBundle(path, pin)
		if err != nil {
			return nil, err
		}
		for _, reserved := range []string{"maintenance", "procurement"} {
			if _, err = catalog.Load(reserved); err == nil {
				return nil, errors.New("reserved native pack")
			}
		}
		return catalog, nil
	}
	return domainpack.NewEditions([]domainpack.Factory{procurement.New, maintenance.New}, maintenance.NewV11, maintenance.NewV12)
}

func Load(name string) (*domainpack.Pack, error) {
	if os.Getenv("TESSORA_PACK_FILE") != "" && name == "" {
		return nil, errors.New("explicit pack selector required")
	}
	catalog, err := Catalog()
	if err != nil {
		return nil, err
	}
	return catalog.Load(name)
}
