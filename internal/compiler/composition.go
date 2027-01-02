package compiler

import (
	"maps"
	"slices"
	"strings"

	"example.com/tessora/internal/control"
	"example.com/tessora/sdk/go/pack"
)

// The parent declares the result it consumes. The child is resolved in
// the caller's namespace at publication and again at root admission.
type childContract struct {
	input, output pack.Shape
}

func (p *Plan) caseIdentity() bool {
	if p.data == nil {
		return false
	}
	id, rev := p.data.Properties["caseId"], p.data.Properties["revision"]
	return id.Type == "string" && id.MinLength > 0 && !id.Nullable && id.Default == nil &&
		rev.Type == "integer" && !rev.Nullable && rev.Default == nil
}

// Mixed graphs need explicit opt-in for automatic cuts at settled barriers.
func (p *Plan) MixedComposition() bool {
	for _, n := range p.nodes {
		if n.Control && (n.InheritCase || n.Kind == "human" || n.Compensate != "") {
			return true
		}
	}
	return false
}

func (p *Plan) childOptions(n *Node) error {
	if !releaseRef.MatchString(n.Uses) {
		return n.invalid("/uses", "typed children require a pinned release")
	}
	if n.Compensate != "" && n.Restarts != 0 {
		p.found.add(n.invalid("/bind/restarts", "compensated calls cannot replay"))
	}
	if raw, present := n.Bind["inheritCase"]; present {
		if raw != true || !p.caseIdentity() || n.Restarts != 0 {
			p.found.add(n.invalid("/bind/inheritCase", "require true, a case-bound parent and no child replay"))
		} else {
			n.InheritCase = true
		}
		delete(n.Bind, "inheritCase")
	}
	result, ok := pack.Inputs(n.Bind["returns"])
	if !ok || !plainResult(result) {
		p.found.add(n.invalid("/bind/returns", "expected closed result fields without defaults or artifacts"))
	}
	delete(n.Bind, "returns")
	if raw, exists := n.Bind["project"]; exists {
		fields, ok := raw.(map[string]any)
		if n.Kind != "map" || !ok || len(fields) == 0 || len(fields) > 64 {
			p.found.add(n.invalid("/bind/project", "expected map item fields"))
			p.found.doubt(n.ID)
		} else {
			n.Project = map[string]string{}
			for _, k := range slices.Sorted(maps.Keys(fields)) {
				path, ok := fields[k].(string)
				if !ok || !strings.HasPrefix(path, "$") {
					p.found.add(n.invalid(child("/bind/project", k), "expected a path"))
					p.found.doubt(n.ID)
					continue
				}
				n.Project[k] = path
			}
		}
		delete(n.Bind, "project")
	}
	if p.links == nil {
		p.links = map[string]childContract{}
	}
	p.links[n.ID] = childContract{output: result}
	return nil
}

func plainResult(s pack.Shape) bool {
	if s.Default != nil || s.Type == "artifact" {
		return false
	}
	for _, f := range s.Properties {
		if !plainResult(f) {
			return false
		}
	}
	return s.Items == nil || plainResult(*s.Items)
}

func (p *Plan) boundShape(n Node, raw any) (pack.Shape, bool) {
	if s, ok := raw.(string); ok && strings.HasPrefix(s, "$") && !strings.HasPrefix(s, "$$") {
		return p.source(n, s)
	}
	return control.Scalar(raw)
}

func (p *Plan) mapField(n Node, item pack.Shape, path string) (pack.Shape, bool) {
	parts := strings.Split(path, ".")
	switch parts[0] {
	case "$index":
		return pack.Shape{Type: "integer"}, len(parts) == 1
	case "$item":
		for _, name := range parts[1:] {
			field, ok := item.Properties[name]
			if !ok || item.Type != "object" || item.Nullable {
				return pack.Shape{}, false
			}
			item = field
		}
		return item, true
	default:
		return p.source(n, path)
	}
}

func (p *Plan) bindChild(n Node) error {
	bad := func() error { return n.invalid("/bind", "expected a typed object per child and a bounded collection") }
	var in pack.Shape
	if n.Kind == "map" {
		path, _ := n.Bind["items"].(string)
		list, ok := p.source(n, path)
		if !ok || list.Type != "array" || list.Nullable || list.Items == nil || list.MaxItems > n.Limit {
			return bad()
		}
		in = *list.Items
		if n.Project != nil {
			in = pack.Shape{Type: "object", Properties: map[string]pack.Shape{}}
			for k, path := range n.Project {
				field, ok := p.mapField(n, *list.Items, path)
				if !ok || field.Type == "artifact" {
					return bad()
				}
				in.Properties[k] = field
			}
		}
	} else if fields, ok := n.Bind["input"].(map[string]any); ok {
		in = pack.Shape{Type: "object", Properties: map[string]pack.Shape{}}
		for k, v := range fields {
			field, ok := p.boundShape(n, v)
			if !ok || field.Type == "artifact" {
				return bad()
			}
			in.Properties[k] = field
		}
	} else {
		path, _ := n.Bind["input"].(string)
		var ok bool
		in, ok = p.source(n, path)
		if !ok {
			return bad()
		}
	}
	if in.Type != "object" || in.Nullable || len(in.Properties) == 0 || len(in.Properties) > 64 {
		return bad()
	}
	for _, key := range []string{"caseId", "revision"} {
		if _, ok := in.Properties[key]; ok {
			return bad()
		}
	}
	contract := p.links[n.ID]
	if n.InheritCase {
		in.Properties = maps.Clone(in.Properties)
		for _, name := range []string{"caseId", "revision"} {
			in.Properties[name] = p.data.Properties[name]
		}
	}
	contract.input = in
	p.links[n.ID] = contract
	return nil
}

// Infer exports while compiler-only capability ports are available.
// Legacy graphs and unprovable summaries remain valid as roots.
func (p *Plan) captureExports(n Node) {
	result := pack.Shape{Type: "object", Properties: map[string]pack.Shape{}}
	for k, v := range n.Bind {
		field, ok := p.boundShape(n, v)
		if !ok {
			result = pack.Shape{}
			break
		}
		result.Properties[k] = field
	}
	p.exports = append(p.exports, result)
}

func fitsInput(given, want pack.Shape) bool {
	for key, f := range given.Properties {
		target, ok := want.Properties[key]
		if !ok || !compatibleShape(f, target) {
			return false
		}
	}
	for key, f := range want.Properties {
		if _, ok := given.Properties[key]; !ok && f.Default == nil {
			return false
		}
	}
	return true
}

// Recovery is never inherited through a race or quorum branch. The
// admission walk checks all paths, including repeated uses of a digest.
func (p *Plan) StableDependency(digest string) bool {
	if p.variables == nil {
		return false
	}
	for id := range p.early {
		if p.lock[p.nodes[id].Uses] == digest {
			return false
		}
	}
	return true
}

func (p *Plan) TypedHandler(digest string) bool {
	for _, n := range p.nodes {
		if n.Control && n.Compensate != "" && p.lock[n.Compensate] == digest {
			return true
		}
	}
	return false
}

// The store applies this test transitively. A reverse workflow may compose
// pure typed calls and windows, never authorizations or a second undo stack.
func (p *Plan) PureHandler() bool {
	if p.Triggerable() {
		return true
	}
	if p.variables == nil || len(p.Artifacts()) != 0 {
		return false
	}
	for _, n := range p.nodes {
		switch n.Kind {
		case "call", "map":
			if !n.Control || n.Compensate != "" || n.InheritCase || !releaseRef.MatchString(n.Uses) {
				return false
			}
		case "task":
			if strings.HasPrefix(n.Uses, "agent.") || strings.HasPrefix(n.Uses, "effect.") {
				return false
			}
		case "join":
			if n.Uses != "" {
				return false
			}
		case "end", "fork", "if", "switch", "set", "while", "doWhile", "forEach", "break", "continue":
		default:
			return false
		}
	}
	return true
}

func (p *Plan) AcceptsChild(child *Plan) bool {
	for id, link := range p.links {
		n := p.nodes[id]
		// The handler receives exactly the committed forward result. No case
		// authority, external operations, untyped inputs or artifact readers.
		if n.Compensate != "" && p.lock[n.Compensate] == child.Digest() {
			if child.data == nil || !child.PureHandler() || !fitsInput(link.output, *child.data) {
				return false
			}
			for _, key := range []string{"caseId", "revision"} {
				if _, ok := child.data.Properties[key]; ok {
					return false
				}
			}
		}
		if p.lock[n.Uses] != child.Digest() {
			continue
		}
		if child.data == nil || len(child.Artifacts()) != 0 || len(child.exports) == 0 || !fitsInput(link.input, *child.data) {
			return false
		}
		if n.InheritCase && !child.caseIdentity() {
			return false
		}
		for _, key := range []string{"caseId", "revision"} {
			if _, ok := child.data.Properties[key]; ok != n.InheritCase {
				return false
			}
		}
		for _, result := range child.exports {
			if !compatibleShape(result, link.output) {
				return false
			}
		}
	}
	return true
}

func (p *Plan) RestartableLeaf() bool {
	if !p.extended {
		return true
	}
	if p.data == nil || !p.Triggerable() {
		return false
	}
	for _, n := range p.nodes {
		if n.Kind == "fork" {
			return false
		}
	}
	return true
}

func (p *Plan) ValidChildOutput(id string, out map[string]any) bool {
	link, ok := p.links[id]
	if !ok {
		return false
	}
	_, valid := link.output.Normalize(out)
	return valid
}
