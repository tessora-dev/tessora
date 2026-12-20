package dataflow

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"

	"example.com/tessora/internal/native"
	"example.com/tessora/internal/verify"
)

type Position struct {
	Node string `json:"node"`
	X    int64  `json:"x"`
	Y    int64  `json:"y"`
}
type Layout struct {
	Plan      string     `json:"plan"`
	Positions []Position `json:"positions"`
}
type Profile struct {
	FlowSchema, LayoutSchema []byte
	Resolve                  Resolver
}
type Document struct {
	Original   []byte
	Diagnostic error
	Graph      *Graph
	Layout     Layout
	profile    Profile
}

func (p Profile) Open(raw, layout []byte) *Document {
	d := &Document{Original: bytes.Clone(raw), profile: p}
	d.Graph, d.Diagnostic = Compile(raw, p.FlowSchema, p.Resolve)
	if d.Diagnostic != nil {
		return d
	}
	if len(layout) == 0 {
		d.Layout.Plan = d.Graph.Digest
		for i, n := range d.Graph.Order {
			d.Layout.Positions = append(d.Layout.Positions, Position{n, int64(i%3) * 260, int64(i/3) * 152})
		}
	} else if !verify.FixtureShape(layout, p.LayoutSchema) || json.Unmarshal(layout, &d.Layout) != nil {
		d.Diagnostic = invalid
	}
	if d.Diagnostic == nil {
		d.Diagnostic = d.validateLayout()
	}
	return d
}
func (d *Document) validateLayout() error {
	if d.Layout.Plan != d.Graph.Digest {
		return errors.New("/plan")
	}
	seen := map[string]bool{}
	for _, p := range d.Layout.Positions {
		if seen[p.Node] || d.Graph.Nodes[p.Node].ID == "" {
			return errors.New("/positions")
		}
		seen[p.Node] = true
	}
	if len(seen) != len(d.Graph.Order) || !verify.FixtureShape(marshal(d.Layout), d.profile.LayoutSchema) {
		return errors.New("/positions")
	}
	return nil
}
func marshal(v any) []byte { b, _ := native.Canonical(v); return b }

// Review includes every executable pin as well as information outside
// source that could invalidate a human decision.
type Review struct {
	Node, Bundle, Capability, Binding, Input, Output, Effect, Reviewer string
	Estimated, Maximum                                                 int64
}

func (g *Graph) Review() []Review {
	var out []Review
	for _, id := range g.Order {
		n, c := g.Nodes[id], g.Contracts[id]
		out = append(out, Review{id, n.Bundle, n.Capability, n.Binding, n.Input, n.OutputSchema, n.Effect, c.Reviewer, c.Estimated, c.Maximum})
	}
	return out
}
func (g *Graph) Target() string { return native.Digest([]any{g.Digest, g.Review()}) }

func (d *Document) Export() ([]byte, []byte, error) {
	if d.Diagnostic != nil || d.Graph == nil {
		return nil, nil, ReadOnly
	}
	if e := d.validateLayout(); e != nil {
		return nil, nil, e
	}
	g, e := Compile(d.Graph.Source, d.profile.FlowSchema, d.profile.Resolve)
	if e != nil {
		return nil, nil, e
	}
	if !bytes.Equal(g.Source, d.Graph.Source) || g.Target() != d.Graph.Target() || !slices.Equal(g.Order, d.Graph.Order) {
		return nil, nil, errors.New("review changed")
	}
	return g.Source, marshal(d.Layout), nil
}
