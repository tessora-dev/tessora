package domainpack

import (
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"

	"example.com/tessora/internal/canonical"
)

type Factory func() (*Pack, error)

// Catalog is a host-local snapshot. Validate the entire list before exposing
// any pack, using each declaration as the sole source of its selection ID.
type Catalog struct {
	packs map[string]Pack
}

func NewCatalog(factories ...Factory) (*Catalog, error) {
	return NewEditions(factories)
}

// Bare IDs always resolve to the declared default, never to the highest version.
func NewEditions(defaults []Factory, extra ...Factory) (*Catalog, error) {
	factories := append(slices.Clone(defaults), extra...)
	c := &Catalog{packs: make(map[string]Pack, len(factories))}
	for i, factory := range factories {
		if factory == nil {
			return nil, fmt.Errorf("nil domain pack factory %d", i)
		}
		p, err := factory()
		if err != nil {
			return nil, fmt.Errorf("domain pack factory %d: %w", i, err)
		}
		if p == nil || p.roles == nil || !validDeclaration(p.studio, p.pools != nil) || (p.pools == nil && p.plan == nil) {
			return nil, fmt.Errorf("invalid domain pack declaration at %d", i)
		}
		id := p.ID()
		if len(p.Selector()) > 160 || strings.ContainsAny(id+p.studio.Version, "@/ \t\r\n") {
			return nil, errors.New("invalid pack selector")
		}
		_, known := c.packs[id]
		if i < len(defaults) && known || i >= len(defaults) && !known {
			return nil, fmt.Errorf("duplicate or missing default %q", id)
		}
		selector := p.Selector()
		if p.Manifest().Digest == "" {
			return nil, errors.New("invalid pack manifest")
		}
		if _, dup := c.packs[selector]; dup {
			return nil, fmt.Errorf("duplicate edition %q", selector)
		}
		if !known {
			c.packs[id] = *p
		}
		c.packs[selector] = *p
	}
	return c, nil
}

func validDeclaration(d Declaration, headless bool) bool {
	if d.ID == "" || strings.TrimSpace(d.ID) != d.ID || strings.TrimSpace(d.Version) == "" || strings.TrimSpace(d.Title) == "" || (!headless && len(d.Suggestions) == 0) {
		return false
	}
	for name, pin := range d.Readers {
		if _, e := hex.DecodeString(pin); e != nil || len(pin) != 64 || strings.ToLower(pin) != pin || strings.TrimSpace(name) == "" {
			return false
		}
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

func (p *Pack) Selector() string {
	if p == nil {
		return ""
	}
	return p.ID() + "@" + p.studio.Version
}

// Manifest describes reviewed, compiled-in data. Its digest is an identity
// for a rollout intent, not a signature or proof of the executable.
type Manifest struct {
	Publisher string `json:"publisher,omitempty"`
	Selector  string `json:"selector"`
	Declaration

	Readers map[string]string `json:"readers,omitempty"`
	Digest  string            `json:"digest,omitempty"`
}

func (p *Pack) Manifest() Manifest {
	d := p.Studio()
	m := Manifest{Publisher: p.Permit().Publisher, Selector: p.Selector(), Declaration: d, Readers: d.Readers}
	m.Digest, _ = canonical.Digest(m)
	return m
}
func (c *Catalog) Editions(id string) []Manifest {
	list := []Manifest{}
	for k, p := range c.packs {
		if k == p.Selector() && p.ID() == id {
			list = append(list, p.Manifest())
		}
	}
	slices.SortFunc(list, func(a, b Manifest) int { return strings.Compare(a.Selector, b.Selector) })
	return list
}
