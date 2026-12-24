package domainpack

import (
	"errors"
	"fmt"
	"strings"
)

type Factory func() (*Pack, error)

// Catalog is a host-local snapshot. Validate the entire list before exposing
// any pack, using each declaration as the sole source of its selection ID.
type Catalog struct {
	packs map[string]Pack
}

func NewCatalog(factories ...Factory) (*Catalog, error) {
	c := &Catalog{packs: make(map[string]Pack, len(factories))}
	for i, factory := range factories {
		if factory == nil {
			return nil, fmt.Errorf("nil domain pack factory %d", i)
		}
		p, err := factory()
		if err != nil {
			return nil, fmt.Errorf("domain pack factory %d: %w", i, err)
		}
		if p == nil || p.plan == nil || p.roles == nil || !validDeclaration(p.studio) {
			return nil, fmt.Errorf("invalid domain pack declaration at %d", i)
		}
		if _, exists := c.packs[p.ID()]; exists {
			return nil, fmt.Errorf("duplicate domain pack %q", p.ID())
		}
		c.packs[p.ID()] = *p
	}
	return c, nil
}

func validDeclaration(d Declaration) bool {
	if d.ID == "" || strings.TrimSpace(d.ID) != d.ID || strings.TrimSpace(d.Version) == "" || strings.TrimSpace(d.Title) == "" || len(d.Suggestions) == 0 {
		return false
	}
	for _, s := range d.Suggestions {
		if strings.TrimSpace(s.Label) == "" || strings.TrimSpace(s.Instruction) == "" {
			return false
		}
	}
	return true
}

func (c *Catalog) Load(name string) (*Pack, error) {
	if name == "" {
		return nil, nil
	}
	p, ok := c.packs[name]
	if !ok {
		return nil, errors.New("unknown TESSORA_DOMAIN_PACK")
	}
	return &p, nil
}
