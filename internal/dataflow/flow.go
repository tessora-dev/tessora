// Package dataflow implements the opt-in dataflow-1 source profile. No
// workflow is admitted or executed by parsing, compiling or editing it.
package dataflow

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"example.com/tessora/internal/native"
	"example.com/tessora/internal/verify"
	"go.yaml.in/yaml/v3"
)

const Language = "dataflow-1"

var ReadOnly = errors.New("unsupported language, read only")
var invalid = errors.New("malformed source")

type Object = map[string]any
type Reference struct {
	Producer string `json:"producer"`
	Pointer  string `json:"pointer"`
	Shape    string `json:"shape"`
	Field    string `json:"field"`
}
type Node struct {
	ID, Bundle, Capability, Binding, Input, OutputSchema, Effect string
	Needs                                                        []string
}
type Contract struct {
	Input, Output      Object
	Reviewer           string
	Estimated, Maximum int64
}
type Resolver func(Node) (Contract, error)
type Graph struct {
	Source                                                 []byte
	Digest, Tenant, Namespace, Owner, Author, ID, Boundary string
	Order                                                  []string
	Nodes                                                  map[string]Node
	Refs                                                   map[string][]Reference
	Contracts                                              map[string]Contract
}

var token = regexp.MustCompile("^[a-z][a-z0-9_-]{0,62}$")

// Only JSON-compatible YAML is accepted. Inspect the tree before decoding
// so aliases, tags, implicit dates and duplicate keys cannot change meaning.
func source(raw []byte) (Object, []byte, error) {
	if !utf8.Valid(raw) || len(raw) > 1<<20 {
		return nil, nil, invalid
	}
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	var doc yaml.Node
	if dec.Decode(&doc) != nil || len(doc.Content) != 1 || dec.Decode(&yaml.Node{}) != io.EOF {
		return nil, nil, invalid
	}
	var valid func(*yaml.Node, int) bool
	valid = func(n *yaml.Node, d int) bool {
		if d > 64 || n.Anchor != "" || n.Style&yaml.TaggedStyle != 0 {
			return false
		}
		switch n.Kind {
		case yaml.MappingNode, yaml.SequenceNode:
			for j, c := range n.Content {
				if n.Kind == yaml.MappingNode && j%2 == 0 && c.Tag != "!!str" {
					return false
				}
				if !valid(c, d+1) {
					return false
				}
			}
			return true
		case yaml.ScalarNode:
			switch n.Tag {
			case "!!str":
				return !strings.Contains(n.Value, "${") && !strings.Contains(n.Value, "{{")
			case "!!bool", "!!int", "!!null":
				return json.Valid([]byte(n.Value))
			}
		}
		return false
	}
	var v Object
	if !valid(doc.Content[0], 0) || doc.Decode(&v) != nil {
		return nil, nil, invalid
	}
	canonical, e := native.Canonical(v)
	return v, canonical, e
}
func property(v Object, key string) (Object, bool) {
	props, _ := v["properties"].(Object)
	field, ok := props[key].(Object)
	required, _ := v["required"].([]any)
	return field, ok && token.MatchString(key) && v["type"] == "object" && v["additionalProperties"] == false && slices.Contains(required, any(key))
}
func selectShape(v Object, pointer string) (Object, bool) {
	if !strings.HasPrefix(pointer, "/") {
		return nil, false
	}
	for _, part := range strings.Split(pointer[1:], "/") {
		var ok bool
		if v, ok = property(v, part); !ok {
			return nil, false
		}
	}
	return v, true
}
func Compile(raw, schema []byte, resolve Resolver) (*Graph, error) {
	doc, canonical, e := source(raw)
	if e != nil {
		return nil, e
	}
	if doc["language"] != Language {
		return nil, ReadOnly
	}
	if resolve == nil || !verify.FixtureShape(canonical, schema) {
		return nil, invalid
	}
	var wire struct {
		Plan struct {
			Tenant, Namespace, Owner, Author, ID, RequestedBoundary string
			Nodes                                                   []Node
		}
		Edges []struct {
			Consumer  string
			Reference Reference
		}
	}
	if json.Unmarshal(canonical, &wire) != nil {
		return nil, invalid
	}
	p := wire.Plan
	g := &Graph{Source: canonical, Digest: native.Digest(doc), Tenant: p.Tenant, Namespace: p.Namespace, Owner: p.Owner, Author: p.Author, ID: p.ID, Boundary: p.RequestedBoundary, Nodes: map[string]Node{}, Refs: map[string][]Reference{}, Contracts: map[string]Contract{}}
	pending := map[string]Node{}
	for j, n := range p.Nodes {
		if _, dup := pending[n.ID]; dup {
			return nil, fmt.Errorf("/plan/nodes/%d/id", j)
		}
		pending[n.ID] = n
	}
	for j, n := range p.Nodes {
		next := ""
		for id, c := range pending {
			ready := true
			for _, dep := range c.Needs {
				if _, ok := g.Nodes[dep]; !ok {
					ready = false
					break
				}
			}
			if ready && (next == "" || id < next) {
				next = id
			}
		}
		if n.ID != next {
			return nil, fmt.Errorf("/plan/nodes/%d/needs", j)
		}
		delete(pending, n.ID)
		pin, e := resolve(n)
		if e != nil {
			return nil, e
		}
		if native.Digest(pin.Output) != n.OutputSchema || pin.Maximum < pin.Estimated || pin.Estimated < 0 {
			return nil, fmt.Errorf("/plan/nodes/%d/pins", j)
		}
		g.Order = append(g.Order, n.ID)
		g.Nodes[n.ID] = n
		g.Contracts[n.ID] = pin
	}
	last := ""
	for j, edge := range wire.Edges {
		id, r := edge.Consumer, edge.Reference
		key := id + "\x00" + r.Field
		if key <= last || !slices.Contains(g.Nodes[id].Needs, r.Producer) {
			return nil, fmt.Errorf("/edges/%d", j)
		}
		last = key
		out, ok := selectShape(g.Contracts[r.Producer].Output, r.Pointer)
		if !ok {
			return nil, fmt.Errorf("/edges/%d/reference/pointer", j)
		}
		field, ok := property(g.Contracts[id].Input, r.Field)
		if !ok || native.Digest(out) != r.Shape || native.Digest(field) != r.Shape {
			return nil, fmt.Errorf("/edges/%d/reference/shape", j)
		}
		g.Refs[id] = append(g.Refs[id], r)
	}
	for j, id := range g.Order {
		refs := g.Refs[id]
		if len(refs) == 0 {
			continue
		}
		required, _ := g.Contracts[id].Input["required"].([]any)
		if len(refs) != len(required) || g.Nodes[id].Input != native.Digest(refs) {
			return nil, fmt.Errorf("/plan/nodes/%d/input", j)
		}
	}
	return g, nil
}

type Proof struct {
	Tenant         string `json:"tenant"`
	Namespace      string `json:"namespace"`
	Plan           string `json:"plan"`
	Run            string `json:"run"`
	Generation     int64  `json:"generation"`
	Node           string `json:"node"`
	Artifact       string `json:"artifact"`
	OutputSchema   string `json:"outputSchema"`
	Receipt        string `json:"receipt"`
	Classification string `json:"classification"`
}
type Resolution struct {
	Plan       string   `json:"plan"`
	Run        string   `json:"run"`
	Generation int64    `json:"generation"`
	Node       string   `json:"node"`
	Proofs     []string `json:"proofs"`
	Input      string   `json:"input"`
}

func Valid(v any, shape Object) bool {
	b, e := native.Canonical(v)
	if e != nil {
		return false
	}
	s, e := native.Canonical(shape)
	return e == nil && verify.FixtureShape(b, s)
}
func (g *Graph) Project(id string, load func(string) (Proof, Object, error)) (Object, []string, error) {
	result := Object{}
	var proofs []string
	if len(g.Refs[id]) == 0 {
		return nil, nil, invalid
	}
	for _, r := range g.Refs[id] {
		p, v, e := load(r.Producer)
		if e != nil {
			return nil, nil, e
		}
		if native.Digest(v) != p.Artifact || p.Node != r.Producer || p.Plan != g.Digest || p.OutputSchema != g.Nodes[p.Node].OutputSchema || !Valid(v, g.Contracts[p.Node].Output) {
			return nil, nil, errors.New("/artifact")
		}
		var selected any = v
		for _, name := range strings.Split(r.Pointer[1:], "/") {
			m, ok := selected.(Object)
			if !ok || m[name] == nil {
				return nil, nil, errors.New("/pointer")
			}
			selected = m[name]
		}
		result[r.Field] = selected
		proofs = append(proofs, native.Digest(p))
	}
	if !Valid(result, g.Contracts[id].Input) {
		return nil, nil, errors.New("/input")
	}
	return result, proofs, nil
}
