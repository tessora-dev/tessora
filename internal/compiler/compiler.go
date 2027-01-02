// Package compiler validates and locks the structured M1 graph profile.
package compiler

import (
	"encoding/json"
	"example.com/tessora/sdk/go/pack"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	schema "github.com/santhosh-tekuri/jsonschema/v6"

	"example.com/tessora/internal/control"
	"example.com/tessora/internal/graph"
	"example.com/tessora/internal/registry"
)

type Node graph.Node

// Step returns an isolated execution view without exposing compiler state.
func (p *Plan) Step(id string) graph.Node { return graph.Node(p.Node(id)) }

func (n Node) EdgeID(label string) string { return n.ID + "/" + label }

func (p *Plan) Visible(at, source string) bool { return p.visible[at][source] }

type Plan struct {
	links                                map[string]childContract
	exports                              []pack.Shape
	variables                            map[string]any
	blocks                               map[string][]string
	data                                 *pack.Shape
	structured                           bool
	early                                map[string]bool
	visible                              map[string]map[string]bool
	contracts                            map[string]Contract
	decisions                            map[string]Decision
	required                             Ports
	catalog                              *registry.Catalog
	extended                             bool
	start, namespace, digest, lockDigest string
	nodes                                map[string]Node
	lock                                 map[string]string
	graph                                []byte
	found                                *problems // only during compilation
}

// Triggerable permits pure leaf tasks including structured Domain Pack inputs.
// No calls, approvals, native effects or custom join handlers.
func (p *Plan) Triggerable() bool {
	if len(p.Artifacts()) > 0 {
		return false
	}
	for _, n := range p.nodes {
		switch n.Kind {
		case "task":
			if strings.HasPrefix(n.Uses, "agent.") || strings.HasPrefix(n.Uses, "effect.") {
				return false
			}
		case "end", "fork", "if", "switch", "set", "while", "doWhile", "forEach", "break", "continue":
		case "join":
			if n.Uses != "" {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// TriggerWorkflow checks every node. The store repeats this for every
// transitive pinned dependency before starting the root.
func (p *Plan) TriggerWorkflow(withCase bool) bool {
	if len(p.Artifacts()) > 0 {
		return false
	}
	for _, n := range p.nodes {
		switch n.Kind {
		case "task":
			if strings.HasPrefix(n.Uses, "agent.") || strings.HasPrefix(n.Uses, "effect.") {
				return false
			}
		case "human", "wait":
			if !withCase {
				return false
			}
		case "call", "map":
			if !strings.HasPrefix(n.Uses, "release:") {
				return false
			}
		case "join":
			if n.Uses != "" {
				return false
			}
		case "fork", "end", "decision", "if", "switch", "set", "while", "doWhile", "forEach", "break", "continue":
		default:
			return false
		}
	}
	return true
}

func (p *Plan) Extended() bool          { return p.extended }
func (p *Plan) Len() int                { return len(p.nodes) }
func (p *Plan) Digest() string          { return p.digest }
func (p *Plan) LockDigest() string      { return p.lockDigest }
func (p *Plan) Lock() map[string]string { return maps.Clone(p.lock) }
func (p *Plan) Start() string           { return p.start }
func (p *Plan) Namespace() string       { return p.namespace }
func (p *Plan) Graph() []byte           { return slices.Clone(p.graph) }
func (p *Plan) Node(id string) Node {
	n := p.nodes[id]
	n.Edges = maps.Clone(n.Edges)
	n.Project = maps.Clone(n.Project)
	n.Reads = slices.Clone(n.Reads)
	n.Bind = maps.Clone(n.Bind)
	for k, v := range n.Bind {
		switch v.(type) {
		case map[string]any, []any:
			b, _ := json.Marshal(v)
			var copy any
			json.Unmarshal(b, &copy)
			n.Bind[k] = copy
		}
	}
	return n
}

func Compile(src []byte) (*Plan, error) {
	return CompileWithProfile(src, Profile{})
}

func CompileWithProfile(src []byte, profile Profile) (*Plan, error) {
	cat, err := registry.Development()
	if err != nil {
		return nil, err
	}
	return compileCatalog(src, cat, profile, false)
}
func CompileCatalog(src []byte, cat *registry.Catalog) (*Plan, error) {
	return compileCatalog(src, cat, Profile{}, true)
}

// A bind problem does not stop the check. Each one is recorded, and any
// other problem ends the check as before and is reported after them.
func compileCatalog(src []byte, cat *registry.Catalog, profile Profile, external bool) (*Plan, error) {
	found := &problems{}
	p, err := compileGraph(src, cat, profile, external, found)
	if err = found.result(err); err != nil {
		return nil, err
	}
	p.found = nil
	return p, nil
}

func compileGraph(src []byte, cat *registry.Catalog, profile Profile, external bool, found *problems) (*Plan, error) {
	m, err := parse(src)
	if err != nil {
		return nil, err
	}
	data, typed := m["data"]
	spec, controlled := m["control"]
	workflow := cat.Workflow
	if controlled {
		workflow, err = registry.ControlSchema()
		if err != nil {
			return nil, err
		}
	} else {
		delete(m, "data")
	}
	if err := workflow.Validate(m); err != nil {
		return nil, structural(m, err)
	}
	p := &Plan{
		catalog: cat, start: m["start"].(string), namespace: m["namespace"].(string),
		nodes: map[string]Node{}, lock: map[string]string{},
		contracts: map[string]Contract{}, decisions: map[string]Decision{}, required: Ports{},
		found: found,
	}
	if controlled {
		p.variables = spec.(map[string]any)["vars"].(map[string]any)
		raw, _ := json.Marshal(p.variables)
		if len(raw) > 8192 {
			return nil, issue("LIMIT_EXCEEDED", "", "/control/vars", "maximum 8 KiB")
		}
		for _, v := range p.variables {
			if _, ok := control.Scalar(v); !ok {
				return nil, issue("INVALID_SCHEMA", "", "/control/vars", "unsafe variable")
			}
		}
	}
	if typed {
		shape, ok := pack.Inputs(data)
		if !ok {
			return nil, issue("INVALID_SCHEMA", "", "/data", "invalid closed workflow input contract")
		}
		for _, name := range []string{"caseId", "revision"} {
			if shape.Properties[name].Default != nil {
				return nil, issue("INVALID_SCHEMA", "", "/data/"+name, "no defaults on case identity")
			}
		}
		p.data = &shape
		p.extended = true
		m["data"] = data
	}
	nodes := m["nodes"].([]any)
	for i, raw := range nodes {
		obj := raw.(map[string]any)
		var n Node
		b, _ := json.Marshal(obj)
		if err := json.Unmarshal(b, &n); err != nil {
			return nil, err
		}
		n.Path = fmt.Sprintf("/nodes/%d", i)
		n.Typed = typed
		n.Control = controlled
		if typed && !(controlled && (control.IsStep(n.Kind) || n.Kind == "human" || n.Kind == "call" || n.Kind == "map")) && n.Kind != "task" && n.Kind != "wait" && n.Kind != "end" && n.Kind != "fork" && n.Kind != "join" {
			return nil, n.invalid("/kind", "unsupported typed node")
		}
		if n.Reply != nil && (n.Kind != "wait" || !controlled || !typed) {
			return nil, n.invalid("/reply", "requires a wait node of a typed control workflow")
		}
		// A wait that an outside system answers needs no case (ADR 008).
		if typed && (n.Kind == "wait" || n.Kind == "human") && n.Reply == nil && !p.caseIdentity() {
			return nil, n.invalid("/bind", n.Kind+" requires caseId and revision")
		}
		if _, ok := p.nodes[n.ID]; ok {
			return nil, n.invalid("/id", "duplicate node ID")
		}
		allowed := []string{"kind", "id", "edges"}
		switch n.Kind {
		case "if", "switch", "set", "while", "doWhile", "forEach", "break", "continue":
			if !controlled {
				return nil, n.invalid("/kind", "requires control profile")
			}
			allowed = append(allowed, "bind")
		case "agent", "decision", "human", "wait", "map", "call":
			p.extended = true
			if err := p.options(&n, profile); err != nil {
				return nil, err
			}
			if controlled && (n.Kind == "call" || n.Kind == "map") {
				if err := p.childOptions(&n); err != nil {
					return nil, err
				}
			}
			extra, err := p.extension(n, profile)
			if err != nil {
				return nil, err
			}
			allowed = append(allowed, extra...)
			allowed = append(allowed, "bind", "maxVisits")
		case "task":
			allowed = append(allowed, "uses", "bind", "maxVisits")
			cap, ok := cat.Providers[n.Uses]
			if !ok {
				return nil, issue("UNRESOLVED_CAPABILITY", n.ID, n.Path+"/uses", "expected pinned provider", slices.Sorted(maps.Keys(cat.Providers))...)
			}
			if external && !strings.HasPrefix(n.Uses, "text.") {
				p.extended = true
				p.structured = true
			}
			if task, declared := cat.Tasks[n.Uses]; declared && !typed {
				for _, ports := range []pack.Ports{task.Inputs, task.Outputs} {
					for _, typ := range ports {
						if typ != "string" && typ != "boolean" {
							return nil, n.invalid("/uses", "typed ports require data")
						}
					}
				}
			} else if typed && !declared && n.Uses != "text.echo@1.0.0" && n.Uses != "text.length@1.0.0" {
				return nil, n.invalid("/uses", "missing dataflow port contract")
			}
			p.lock[n.Uses] = cap.Digest
		case "end":
			allowed = append(allowed, "outcome", "bind")
			switch n.Outcome {
			case "COMPLETED", "REJECTED", "FAILED", "CANCELLED":
			default:
				return nil, n.invalid("/outcome", "expected terminal M1 outcome", "COMPLETED", "REJECTED", "FAILED", "CANCELLED")
			}
			if len(n.Edges) != 0 {
				return nil, n.invalid("/edges", "end must have no outgoing edges")
			}
		case "fork", "join":
			allowed = append(allowed, "pair", "maxVisits")
			if n.Kind == "join" {
				if controlled {
					allowed = append(allowed, "bind")
				}
				allowed = append(allowed, "uses")
				if n.Uses != "" {
					p.extended = true
				}
			}
			if n.Kind == "fork" {
				if len(n.Edges) > 64 {
					return nil, issue("LIMIT_EXCEEDED", n.ID, n.Path+"/edges", "maximum 64 branches")
				}
				if len(n.Edges) < 2 {
					return nil, n.invalid("/edges", "fork requires at least two named branches")
				}
			}
		default:
			return nil, n.invalid("/kind", "unsupported M1 node kind", "task", "fork", "join", "end")
		}
		for _, key := range slices.Sorted(maps.Keys(obj)) {
			if !slices.Contains(allowed, key) {
				return nil, n.invalid("/"+key, "property unavailable on this M1 node", allowed...)
			}
		}
		if (n.Kind == "task" || n.Kind == "join") && (len(n.Edges) != 1 || n.Edges["ok"] == "") {
			return nil, n.invalid("/edges", "expected a single success edge", "ok")
		}
		p.nodes[n.ID] = n
	}
	if p.structured && !typed {
		// In a fixed order: two fields of different types on one run input
		// are a problem, and which one is blamed must not vary.
		for _, id := range slices.Sorted(maps.Keys(p.nodes)) {
			n := p.nodes[id]
			if n.Kind == "task" {
				for _, k := range slices.Sorted(maps.Keys(n.Bind)) {
					v := n.Bind[k]
					s, _ := v.(string)
					if name, ok := strings.CutPrefix(s, "$input."); ok {
						in := cat.Providers[n.Uses].Inputs.Properties[k]
						if in != nil {
							p.required[name] = in.Types.ToStrings()[0]
						}
					}
				}
			}
		}
		profile.Inputs = maps.Clone(p.required)
	}
	if err := p.check(cat, profile.Inputs); err != nil {
		return nil, err
	}
	p.contracts = nil // Port lookup is only needed during compilation.
	slices.SortFunc(nodes, func(a, b any) int {
		return strings.Compare(a.(map[string]any)["id"].(string), b.(map[string]any)["id"].(string))
	})
	p.graph, err = json.Marshal(m)
	if err != nil {
		return nil, err
	}
	p.lockDigest, err = registry.Digest(p.lock)
	if err != nil {
		return nil, err
	}
	p.digest, err = registry.Digest(map[string]any{"graph": m, "lock": p.lock})
	if err != nil {
		return nil, err
	}
	return p, nil
}

func (n Node) invalid(path, msg string, legal ...string) error {
	return issue("INVALID_SCHEMA", n.ID, n.Path+path, msg, legal...)
}

func (p *Plan) check(cat *registry.Catalog, inputs Ports) error {
	ids := slices.Sorted(maps.Keys(p.nodes))
	if _, ok := p.nodes[p.start]; !ok {
		return issue("INVALID_SCHEMA", "", "/start", "missing start node", ids...)
	}
	order := slices.Clone(ids)
	// Check the declaring fork before its reciprocal join.
	slices.SortStableFunc(order, func(a, b string) int { return strings.Compare(p.nodes[a].Kind, p.nodes[b].Kind) })
	for _, id := range order {
		n := p.nodes[id]
		if n.Pair != "" {
			other := p.nodes[n.Pair]
			if other.Pair != id || other.Kind == n.Kind {
				return n.invalid("/pair", "expected reciprocal fork and join")
			}
		}
		for _, key := range slices.Sorted(maps.Keys(n.Edges)) {
			if strings.TrimSpace(key) == "" {
				return n.invalid("/edges", "empty edge label")
			}
			if _, ok := p.nodes[n.Edges[key]]; !ok {
				return n.invalid(child("/edges", key), "missing target", ids...)
			}
		}
	}
	if p.extended {
		return p.checkExtended(cat, ids, inputs)
	}
	for _, id := range ids {
		if p.nodes[id].MaxVisits > 0 {
			return p.nodes[id].invalid("/maxVisits", "requires extended graph")
		}
	}
	seen := map[string]bool{}
	if err := p.walk(cat, p.start, "", seen, map[string]bool{}); err != nil {
		return err
	}
	for _, id := range ids {
		if !seen[id] {
			return p.nodes[id].invalid("/id", "unreachable node")
		}
	}
	return nil
}

// The only M1 split is all-of. Walk each branch with the same incoming
// exports, making new outputs visible only after the paired barrier.
func (p *Plan) walk(cat *registry.Catalog, id, stop string, seen, available map[string]bool) error {
	for id != stop {
		n := p.nodes[id]
		if n.Kind == "join" {
			return n.invalid("/pair", "join entered outside its fork")
		}
		seen[id] = true
		p.bind(cat, n, available)
		switch n.Kind {
		case "end":
			return nil
		case "task":
			available[id] = true
		case "fork":
			merged := maps.Clone(available)
			for _, label := range slices.Sorted(maps.Keys(n.Edges)) {
				target := n.Edges[label]
				if seen[target] || target == n.Pair || p.nodes[target].Kind == "end" {
					return n.invalid(child("/edges", label), "expected a distinct branch reaching the join")
				}
				branch := maps.Clone(available)
				if err := p.walk(cat, target, n.Pair, seen, branch); err != nil {
					return err
				}
				maps.Copy(merged, branch)
			}
			maps.Copy(available, merged)
			n = p.nodes[n.Pair]
			seen[n.ID] = true
		}
		id = n.Edges["ok"]
		if seen[id] || (stop != "" && p.nodes[id].Kind == "end") || (p.nodes[id].Kind == "join" && id != stop) {
			return n.invalid("/edges/ok", "cycle, overlapping branch or bypassed join")
		}
	}
	return nil
}

// bind records every problem of one node's bindings: each field once, by
// name, then each required input that is not bound.
func (p *Plan) bind(cat *registry.Catalog, n Node, available map[string]bool) {
	in := cat.Providers[n.Uses].Inputs
	for _, key := range slices.Sorted(maps.Keys(n.Bind)) {
		v := n.Bind[key]
		path := child(n.Path+"/bind", key)
		var target *schema.Schema
		if in != nil {
			target = in.Properties[key]
			if target == nil {
				p.found.add(issue("UNKNOWN_PORT", n.ID, path, "unknown task input", slices.Sorted(maps.Keys(in.Properties))...))
				continue
			}
		}
		s, _ := v.(string)
		if !strings.HasPrefix(s, "$") || strings.HasPrefix(s, "$$") {
			if strings.HasPrefix(s, "$$") {
				v = s[1:]
			}
			if target != nil && target.Validate(v) != nil {
				p.found.add(issue("INVALID_SCHEMA", n.ID, path, "literal violates input schema"))
			}
			continue
		}
		n.Reads = append(n.Reads, s)
		parts := strings.Split(s, ".")
		var source *schema.Schema
		switch {
		case p.structured && len(parts) == 2 && parts[0] == "$input" && target != nil:
			name := parts[1]
			typ := target.Types.ToStrings()[0]
			if name == "" || name == "caseId" || name == "revision" || (name == "text" && typ != "string") || name == "items" || (p.required[name] != "" && p.required[name] != typ) {
				p.found.add(n.invalid(child("/bind", key), "incompatible run input"))
				continue
			}
			if typ != "string" && typ != "boolean" {
				p.found.add(n.invalid(child("/bind", key), "unsupported run input"))
				continue
			}
			p.required[name] = typ
			continue
		case s == "$input.text":
			if p.extended {
				p.required["text"] = "string"
			}
			// M1 run input has the same nonempty text contract as echo.
			source = cat.Providers["text.echo@1.0.0"].Inputs.Properties["text"]
		case s == "$input" && target == nil:
			continue
		case parts[0] == "$input":
			p.found.add(issue("UNKNOWN_PORT", n.ID, path, "unknown run input", "$input.text"))
			continue
		case len(parts) >= 3 && parts[0] == "$nodes" && parts[2] == "output":
			if !available[parts[1]] {
				p.found.add(issue("PATH_UNAVAILABLE", n.ID, path, "output unavailable in this branch", slices.Sorted(maps.Keys(available))...))
				continue
			}
			producer := p.nodes[parts[1]]
			if p.extended && producer.Kind != "task" && len(parts) == 4 && p.contracts[producer.ID].Outputs[parts[3]] == "string" {
				source = cat.Providers["text.echo@1.0.0"].Inputs.Properties["text"]
				break
			}
			out := cat.Providers[producer.Uses].Outputs
			if out == nil {
				p.found.add(n.invalid(child("/bind", key), "expected typed task output"))
				continue
			}
			if len(parts) == 3 {
				source = out
			} else if len(parts) == 4 && slices.Contains(out.Required, parts[3]) {
				source = out.Properties[parts[3]]
			}
			if source == nil {
				p.found.add(issue("UNKNOWN_PORT", n.ID, path, "unknown or optional output", out.Required...))
				continue
			}
		default:
			p.found.add(issue("PATH_UNAVAILABLE", n.ID, path, "unsupported M1 binding", "$input.text", "$nodes.NAME.output.PORT"))
			continue
		}
		// M1 and pack/v1 expose required scalar ports with identical constraints.
		if target != nil && !compatibleScalar(source, target) {
			p.found.add(issue("INVALID_SCHEMA", n.ID, path, "incompatible port types"))
		}
	}
	if in != nil {
		for _, k := range in.Required {
			if _, ok := n.Bind[k]; !ok {
				p.found.add(n.invalid(child("/bind", k), "missing required input", k))
			}
		}
	}
	p.nodes[n.ID] = n
}

func compatibleScalar(source, target *schema.Schema) bool {
	if source == nil || target == nil {
		return false
	}
	types := target.Types.ToStrings()
	if len(types) != 1 || !slices.Equal(types, source.Types.ToStrings()) {
		return false
	}
	switch types[0] {
	case "boolean":
		return true
	case "string":
		return target.MinLength == nil || source.MinLength != nil && *source.MinLength >= *target.MinLength
	default:
		return false
	}
}

// Input and output policy belongs to the reader that selected the catalog.
func (p *Plan) AcceptsStart(input map[string]any) bool {
	if p.data != nil {
		normalized, ok := p.NormalizeStart(input)
		return ok && reflect.DeepEqual(input, normalized)
	}
	if p.structured && len(input) != len(p.required) {
		return false
	}
	if p.extended {
		return input != nil && p.required.accepts(input)
	}
	return p.AcceptsInput("text.echo@1.0.0", input)
}
func (p *Plan) AcceptsInput(uses string, value map[string]any) bool {
	capability, ok := p.catalog.Providers[uses]
	return ok && capability.Inputs.Validate(value) == nil
}
func (p *Plan) AcceptsOutput(uses string, value map[string]any) bool {
	capability, ok := p.catalog.Providers[uses]
	return ok && capability.Outputs.Validate(value) == nil
}
