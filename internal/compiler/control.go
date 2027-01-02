package compiler

import (
	"maps"
	"slices"
	"strings"

	"example.com/tessora/internal/control"
	"example.com/tessora/sdk/go/pack"
)

func (p *Plan) ControlVariables() map[string]any { return maps.Clone(p.variables) }

func hasKeys[M ~map[string]V, V any](m M, keys ...string) bool {
	if len(m) != len(keys) {
		return false
	}
	for _, key := range keys {
		if _, ok := m[key]; !ok {
			return false
		}
	}
	return true
}

// Verify structural block ownership independently of data availability.
// All back edges must return to the innermost header, in its fork scope.
func (p *Plan) checkBlocks(owner map[string]branch) error {
	p.blocks = map[string][]string{}
	active := map[string]bool{}
	var walk func(string, []string, int) error
	walk = func(id string, stack []string, weight int) error {
		n := p.nodes[id]
		if prior, ok := p.blocks[id]; ok {
			if !slices.Equal(stack, prior) || active[id] {
				return n.invalid("/edges", "unstructured loop or bypassed boundary")
			}
			return nil
		}
		p.blocks[id] = slices.Clone(stack)
		active[id] = true
		defer delete(active, id)
		loop := control.IsLoop(n.Kind)
		if n.MaxVisits != 0 {
			return n.invalid("/maxVisits", "use bind.limit on a loop header")
		}
		n.MaxVisits = weight
		if loop {
			v, _ := n.Bind["limit"].(float64)
			if v < 1 || v > 100 || float64(int(v)) != v || len(stack) >= 8 || !hasKeys(n.Edges, "body", "done") {
				return n.invalid("/bind", "expected body, done and an integer limit from 1 to 100")
			}
			n.Limit = int(v)
			n.MaxVisits = weight * (n.Limit + 1)
			if n.MaxVisits > 1024 {
				return n.invalid("/bind/limit", "nested loop exceeds visit budget")
			}
		}
		p.nodes[id] = n
		if n.Kind == "end" && len(stack) != 0 {
			return n.invalid("/edges", "exit loop via its header or break")
		}
		if n.Kind == "break" || n.Kind == "continue" {
			if len(stack) == 0 || !hasKeys(n.Edges, "ok") || len(n.Bind) != 0 {
				return n.invalid("/edges", "jump requires active loop")
			}
			header := stack[len(stack)-1]
			if owner[id] != owner[header] {
				return n.invalid("/edges", "join branches before leaving an iteration")
			}
			target := header
			if n.Kind == "break" {
				target = p.nodes[header].Edges["done"]
			}
			if n.Edges["ok"] != target {
				return n.invalid("/edges", "wrong loop destination")
			}
			return nil
		}
		for _, label := range slices.Sorted(maps.Keys(n.Edges)) {
			target := n.Edges[label]
			inner, mult := stack, weight
			if loop && label == "body" {
				inner = append(slices.Clip(stack), id)
				mult *= n.Limit
			}
			if len(inner) > 0 {
				header := inner[len(inner)-1]
				if target == header && owner[id] == owner[header] {
					continue
				}
				if target == p.nodes[header].Edges["done"] {
					return n.invalid("/edges", "use break for early exit")
				}
				if p.nodes[target].Kind == "join" && p.nodes[target].Pair == owner[header].fork {
					return n.invalid("/edges", "loop escapes branch")
				}
			}
			if err := walk(target, inner, mult); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk(p.start, nil, 1); err != nil {
		return err
	}
	if len(p.blocks) != len(p.nodes) {
		return issue("INVALID_SCHEMA", "", "/nodes", "unreachable block")
	}
	return p.checkBranchWrites(owner)
}

// A branch always starts with its own copy. Only an explicit all-of
// selection can export it. A nested join writes in its enclosing branch.
func (p *Plan) checkBranchWrites(owner map[string]branch) error {
	writes := map[branch]map[string]bool{}
	for id, b := range owner {
		n := p.nodes[id]
		if b.fork == "" || (n.Kind != "set" && n.Kind != "join") {
			continue
		}
		if writes[b] == nil {
			writes[b] = map[string]bool{}
		}
		for name := range n.Bind {
			writes[b][name] = true
		}
	}
	for _, id := range slices.Sorted(maps.Keys(p.nodes)) {
		join := p.nodes[id]
		if join.Kind != "join" {
			continue
		}
		fork := p.nodes[join.Pair]
		seen := map[string]bool{}
		for label := range fork.Edges {
			for name := range writes[branch{fork.ID, label}] {
				if seen[name] && join.Bind[name] == nil {
					return join.invalid("/bind", "concurrent writes require explicit selection")
				}
				seen[name] = true
			}
		}
		for name, raw := range join.Bind {
			label, _ := raw.(string)
			if !writes[branch{fork.ID, label}][name] {
				return join.invalid("/bind", "selected branch never writes variable")
			}
		}
	}
	return nil
}

// source follows only declared fields. The collection of a forEach is
// resolved outside that loop, so nested lookup always decreases depth.
func (p *Plan) source(n Node, s string) (pack.Shape, bool) {
	parts := strings.Split(s, ".")
	rest := parts[1:]
	var src pack.Shape
	switch parts[0] {
	case "$input":
		if len(rest) == 0 && len(p.Artifacts()) != 0 {
			return src, false
		}
		src = *p.data
	case "$nodes":
		if len(parts) < 3 || parts[2] != "output" || !p.visible[n.ID][parts[1]] {
			return src, false
		}
		producer := p.nodes[parts[1]]
		if producer.Kind != "task" && producer.Kind != "wait" && !(producer.Control && (producer.Kind == "call" || producer.Kind == "map")) {
			return src, false
		}
		src = pack.Shape{Type: "object", Properties: p.ports(producer, true)}
		rest = parts[3:]
	default:
		if p.variables == nil {
			return src, false
		}
		switch parts[0] {
		case "$vars":
			if len(rest) != 1 {
				return src, false
			}
			return control.Scalar(p.variables[rest[0]])
		case "$execution":
			return pack.Shape{Type: "string", MinLength: 1}, len(rest) == 1 && (rest[0] == "id" || rest[0] == "release")
		case "$item", "$index":
			blocks := p.blocks[n.ID]
			if len(blocks) == 0 {
				return src, false
			}
			if parts[0] == "$index" {
				return pack.Shape{Type: "integer"}, len(rest) == 0
			}
			outer := p.nodes[blocks[len(blocks)-1]]
			if outer.Kind != "forEach" {
				return src, false
			}
			path, _ := outer.Bind["items"].(string)
			list, ok := p.source(outer, path)
			if !ok || list.Items == nil {
				return src, false
			}
			src = *list.Items
		default:
			return src, false
		}
	}
	for _, key := range rest {
		next, ok := src.Properties[key]
		if !ok || src.Type != "object" || src.Nullable {
			return pack.Shape{}, false
		}
		src = next
	}
	return src, true
}

// controlEdges reports whether a control step has the edges of its kind. A
// wrong edge set is not a bind problem: it ends the check. checkControl
// reports both kinds at the step's bind.
func controlEdges(n Node) bool {
	switch n.Kind {
	case "if":
		return hasKeys(n.Edges, "then", "else")
	case "set":
		return hasKeys(n.Edges, "ok")
	case "switch":
		cases, ok := n.Bind["cases"].(map[string]any)
		if !ok {
			return true
		}
		for label := range cases {
			if n.Edges[label] == "" {
				return false
			}
		}
		return n.Edges["default"] != "" && len(n.Edges) == len(cases)+1
	}
	return true
}

func (p *Plan) checkControl(n Node) error {
	bad := func() error { return n.invalid("/bind", "invalid control expression, edge set or variable scope") }
	lookup := func(s string) (pack.Shape, bool) {
		x, ok := p.source(n, s)
		if ok {
			n.Reads = append(n.Reads, s)
		}
		return x, ok
	}
	switch n.Kind {
	case "if", "while", "doWhile":
		if n.Kind == "if" {
			if !hasKeys(n.Edges, "then", "else") || !hasKeys(n.Bind, "when") {
				return bad()
			}
		} else if !hasKeys(n.Bind, "when", "limit") {
			return bad()
		}
		typ, ok := control.Infer(n.Bind["when"], lookup)
		if !ok || typ.Type != "boolean" || typ.Nullable {
			return bad()
		}
	case "forEach":
		path, _ := n.Bind["items"].(string)
		list, ok := lookup(path)
		if !hasKeys(n.Bind, "items", "limit") || !ok || list.Type != "array" || list.Nullable || list.Items == nil || list.Items.Type == "artifact" {
			return bad()
		}
	case "switch":
		cases, _ := n.Bind["cases"].(map[string]any)
		typ, ok := control.Infer(n.Bind["value"], lookup)
		if !hasKeys(n.Bind, "value", "cases") || !ok || len(cases) < 1 || len(cases) > 32 || len(n.Edges) != len(cases)+1 || n.Edges["default"] == "" {
			return bad()
		}
		seen := map[any]bool{}
		for label, value := range cases {
			t, valid := control.Scalar(value)
			if label == "default" || n.Edges[label] == "" || !valid || !control.Comparable(typ, t) || seen[value] {
				return bad()
			}
			seen[value] = true
		}
	case "set":
		if len(n.Bind) == 0 || !hasKeys(n.Edges, "ok") {
			return bad()
		}
		for _, key := range slices.Sorted(maps.Keys(n.Bind)) {
			want, known := control.Scalar(p.variables[key])
			got, ok := control.Infer(n.Bind[key], lookup)
			if !known || !ok || !compatibleShape(got, want) {
				return bad()
			}
		}
	case "join":
		for key, raw := range n.Bind {
			label, _ := raw.(string)
			_, known := p.variables[key]
			fork := p.nodes[n.Pair]
			if !known || fork.Edges[label] == "" || n.Threshold != len(fork.Edges) {
				return bad()
			}
		}
	}
	p.nodes[n.ID] = n
	return nil
}
