package compiler

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"example.com/tessora/sdk/go/pack"
)

// data is opt-in. Missing fields can be normalized only at root admission.
// A segment must carry a complete normalized input, never supply new defaults.
func (p *Plan) NormalizeStart(input map[string]any) (map[string]any, bool) {
	if p.data == nil {
		return input, p.AcceptsStart(input)
	}
	raw, err := json.Marshal(input)
	var v map[string]any
	if err != nil || len(raw) > 64<<10 || json.Unmarshal(raw, &v) != nil {
		return nil, false
	}
	x, ok := p.data.Normalize(v)
	if !ok {
		return nil, false
	}
	out := x.(map[string]any)
	b, err := json.Marshal(out)
	return out, err == nil && len(b) <= 64<<10
}

func (p *Plan) Artifacts() []string {
	var fields []string
	if p.data != nil {
		for name, s := range p.data.Properties {
			if s.Type == "artifact" {
				fields = append(fields, name)
			}
		}
	}
	slices.Sort(fields)
	return fields
}

// Only a direct input projected into a declared artifact port grants a read.
func (p *Plan) ArtifactInput(node, port string) string {
	n := p.nodes[node]
	if p.data == nil || n.Kind != "task" || p.ports(n, false)[port].Type != "artifact" {
		return ""
	}
	path, _ := n.Bind[port].(string)
	return strings.TrimPrefix(path, "$input.")
}

func (p *Plan) ports(n Node, output bool) map[string]pack.Shape {
	fields := map[string]pack.Shape{}
	if link, ok := p.links[n.ID]; ok && output {
		if n.Kind == "call" {
			fields["result"] = link.output
		} else {
			fields["results"] = pack.Shape{Type: "array", Items: &link.output, MaxItems: n.Limit}
		}
		return fields
	}
	if n.Kind == "task" {
		if task, ok := p.catalog.Tasks[n.Uses]; ok {
			ports := task.Inputs
			if output {
				ports = task.Outputs
			}
			for k, t := range ports {
				fields[k], _ = pack.ParsePort(t)
			}
		} else {
			cap := p.catalog.Providers[n.Uses]
			schema := cap.Inputs
			if output {
				schema = cap.Outputs
			}
			for _, k := range schema.Required {
				field := schema.Properties[k]
				s := pack.Shape{Type: field.Types.ToStrings()[0]}
				if field.MinLength != nil {
					s.MinLength = int(*field.MinLength)
				}
				fields[k] = s
			}
		}
	} else {
		ports := p.contracts[n.ID].Inputs
		if output {
			ports = p.contracts[n.ID].Outputs
		}
		for k, t := range ports {
			if n.Reply != nil {
				fields[k], _ = pack.ParsePort(t)
				continue
			}
			field := pack.Shape{Type: t}
			if t == "string" {
				field.MinLength = 1
			}
			fields[k] = field
		}
	}
	return fields
}

func compatibleShape(a, b pack.Shape) bool {
	if a.Nullable && !b.Nullable || a.Type != b.Type && !(a.Type == "integer" && b.Type == "number") {
		return false
	}
	switch a.Type {
	case "string":
		return a.MinLength >= b.MinLength
	case "object":
		if len(a.Properties) != len(b.Properties) {
			return false
		}
		for name, v := range b.Properties {
			if !compatibleShape(a.Properties[name], v) {
				return false
			}
		}
	case "array":
		return a.Items != nil && b.Items != nil && a.MaxItems <= b.MaxItems && compatibleShape(*a.Items, *b.Items)
	}
	return true
}

// bindData records every problem of one node's bindings in a typed graph,
// by field name.
func (p *Plan) bindData(n Node, available map[string]bool) {
	if n.Kind == "join" || n.Kind == "fork" {
		if len(n.Bind) > 0 {
			p.found.add(n.invalid("/bind", "no barrier bindings"))
		}
		return
	}
	targets := p.ports(n, false)
	if n.Kind != "end" && len(n.Bind) != len(targets) || len(n.Bind) > 64 {
		p.found.add(n.invalid("/bind", "expected declared input fields"))
		if len(n.Bind) > 64 {
			return
		}
	}
	for _, name := range slices.Sorted(maps.Keys(n.Bind)) {
		v := n.Bind[name]
		path := child("/bind", name)
		target, declared := targets[name]
		if n.Kind != "end" && !declared {
			p.found.add(n.invalid(path, "unknown port"))
			continue
		}
		s, _ := v.(string)
		if !strings.HasPrefix(s, "$") || strings.HasPrefix(s, "$$") {
			if strings.HasPrefix(s, "$$") {
				v = s[1:]
			}
			if target.Type == "artifact" {
				p.found.add(n.invalid(path, "expected direct artifact input"))
				continue
			}
			if declared {
				if _, ok := target.Normalize(v); !ok {
					p.found.add(n.invalid(path, "invalid literal"))
				}
			}
			continue
		}
		source, ok := p.source(n, s)
		if !ok {
			p.found.add(p.unresolved(n, path, s, available))
			continue
		}
		if declared && !compatibleShape(source, target) {
			p.found.add(n.invalid(path, "incompatible data types"))
			continue
		}
		n.Reads = append(n.Reads, s)
	}
	if n.Kind != "end" {
		for _, name := range slices.Sorted(maps.Keys(targets)) {
			if _, bound := n.Bind[name]; !bound {
				p.found.add(n.invalid(child("/bind", name), "missing input"))
			}
		}
	}
	p.nodes[n.ID] = n
}

// unresolved says why a path of a typed graph has no source.
func (p *Plan) unresolved(n Node, path, s string, available map[string]bool) error {
	parts := strings.Split(s, ".")
	switch parts[0] {
	case "$input":
		if len(parts) == 1 && len(p.Artifacts()) != 0 {
			return n.invalid(path, "project artifact fields explicitly")
		}
	case "$nodes":
		if len(parts) < 3 || parts[2] != "output" || !available[parts[1]] {
			return issue("PATH_UNAVAILABLE", n.ID, n.Path+path, "reference outside producer scope")
		}
		if kind := p.nodes[parts[1]].Kind; kind != "task" && kind != "wait" {
			return n.invalid(path, "no typed output")
		}
	default:
		return issue("PATH_UNAVAILABLE", n.ID, n.Path+path, "reference outside producer scope")
	}
	return issue("UNKNOWN_PORT", n.ID, n.Path+path, "unknown field or unsafe traversal")
}

func (p *Plan) permitsReaders(next *Plan) bool {
	if len(next.Artifacts()) == 0 {
		return true
	}
	for id, n := range next.nodes {
		if n.Kind != "task" {
			continue
		}
		for port, t := range next.ports(n, false) {
			if t.Type != "artifact" {
				continue
			}
			old := p.nodes[id]
			if old.Kind != "task" || old.Uses != n.Uses || p.lock[old.Uses] != next.lock[n.Uses] || old.Bind[port] != n.Bind[port] {
				return false
			}
		}
	}
	return true
}
