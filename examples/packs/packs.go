// Package packs is the composition root for the bundled lab applications.
// Only the host chooses a factory. No workflow or browser can register code.
package packs

import (
	"errors"
	maintenance "example.com/tessora/examples/maintenance/pack"
	procurement "example.com/tessora/examples/procurement/pack"
	"example.com/tessora/internal/domainpack"
	public "example.com/tessora/sdk/go/pack"
	"os"
	"time"
)

func Catalog() (*domainpack.Catalog, error) {
	path, pin := os.Getenv("TESSORA_PACK_FILE"), os.Getenv("TESSORA_PACK_SHA256")
	receipt, key := os.Getenv("TESSORA_PACK_RELEASE"), os.Getenv("TESSORA_PACK_PUBLISHER")
	proof, builder := os.Getenv("TESSORA_PACK_PROOF"), os.Getenv("TESSORA_PACK_BUILDER")
	if proof != "" || builder != "" || path != "" || pin != "" || receipt != "" || key != "" {
		if path == "" || pin == "" {
			return nil, errors.New("both pack file and pin required")
		}
		var catalog *domainpack.Catalog
		var err error
		if proof != "" || builder != "" || receipt != "" || key != "" {
			v, e := public.LoadAttested(path, receipt, pin, key, os.Getenv("TESSORA_TENANT"), os.Getenv("TESSORA_NAMESPACE"), proof, builder, time.Now())
			if e != nil {
				return nil, e
			}
			catalog, err = domainpack.FromRelease(v)
		} else {
			catalog, err = domainpack.OpenBundle(path, pin)
		}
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
