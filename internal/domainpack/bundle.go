package domainpack

import (
	"errors"
	"io"
	"maps"
	"os"
	"slices"

	"example.com/tessora/internal/compiler"
	"example.com/tessora/internal/policy"
	"example.com/tessora/internal/registry"
	"example.com/tessora/sdk/go/pack"
)

// OpenBundle is called by the host only, never from a workflow or API request.
func OpenBundle(path, pin string) (*Catalog, error) {
	f, e := os.Open(path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() {
		return nil, errors.New("expected regular pack file")
	}
	raw, e := io.ReadAll(io.LimitReader(f, pack.MaxSize+1))
	if e != nil {
		return nil, e
	}
	return FromBundle(raw, pin)
}

func FromBundle(raw []byte, pin string) (*Catalog, error) {
	bundle, e := pack.Parse(raw, pin)
	if e != nil {
		return nil, e
	}
	return build(bundle, pack.Verified{})
}

func FromRelease(v pack.Verified) (*Catalog, error) {
	if v.Permit().Digest == "" {
		return nil, errors.New("missing signed release")
	}
	return build(v.Bundle(), v)
}
func (p *Pack) Provenance() pack.Build {
	if p == nil {
		return pack.Build{}
	}
	return p.build
}
func (p *Pack) Permit() pack.Permit {
	if p == nil {
		return pack.Permit{}
	}
	return p.permit
}
func build(bundle pack.Bundle, v pack.Verified) (*Catalog, error) {
	var factories []Factory
	for _, edition := range bundle.Editions {
		factories = append(factories, func() (*Pack, error) {
			c, e := registry.Extend(edition.Tasks)
			if e != nil {
				return nil, e
			}
			d := Declaration{ID: edition.ID, Version: edition.Version, Title: edition.Title, Readers: map[string]string{}}
			pools := map[string]string{}
			for _, task := range edition.Tasks {
				d.Readers[task.Uses] = task.Digest()
				pools[task.Uses] = task.Pool()
				if v.Permit().Digest != "" {
					_, _, digest, err := v.Binding(task.Uses)
					if err != nil {
						return nil, err
					}
					provider := c.Providers[task.Uses]
					provider.Digest = digest
					c.Providers[task.Uses] = provider
					d.Readers[task.Uses] = digest
					pools[task.Uses] = "dp_" + digest
				}
			}
			return &Pack{build: v.Provenance(), permit: v.Permit(), studio: d, roles: policy.DomainRoles{}, pools: pools, compile: func(src []byte) (*compiler.Plan, error) { return compiler.CompileCatalog(src, c) }}, nil
		})
	}
	return NewEditions(factories[:1], factories[1:]...)
}

func (p *Pack) Pool(uses string) string {
	switch uses {
	case "text.echo@1.0.0":
		return "echo"
	case "text.length@1.0.0":
		return "length"
	}
	if p == nil {
		return ""
	}
	return p.pools[uses]
}
func (p *Pack) Pools() []string {
	result := []string{"echo", "length"}
	if p != nil {
		result = append(result, slices.Sorted(maps.Values(p.pools))...)
	}
	return result
}
