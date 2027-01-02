package compiler

import (
	"encoding/json"
	"errors"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"example.com/tessora/internal/control"
	"example.com/tessora/internal/registry"
)

// Child definitions are namespace-local and pinned transitively to their pure provider.
func Child(ns, uses string) (*Plan, error) {
	if uses != "lab.echo@1.0.0" && uses != "lab.length@1.0.0" {
		return nil, errors.New("unresolved child")
	}
	port := "text"
	if uses == "lab.length@1.0.0" {
		port = "length"
	}
	raw, _ := json.Marshal(map[string]any{"apiVersion": "wf/v1", "kind": "Workflow", "namespace": ns, "name": "child", "version": "1.0.0", "start": "work", "nodes": []any{
		map[string]any{"id": "work", "kind": "task", "uses": "text." + strings.TrimPrefix(uses, "lab."), "bind": map[string]string{"text": "$input.text"}, "edges": map[string]string{"ok": "done"}},
		map[string]any{"id": "done", "kind": "end", "bind": map[string]string{port: "$nodes.work.output." + port}, "edges": map[string]string{}, "outcome": "COMPLETED"},
	}})
	return Compile(raw)
}

var releaseRef = regexp.MustCompile("^release:[0-9a-f]{64}$")

func (p *Plan) VisitBudget() int {
	total := 0
	for _, n := range p.nodes {
		total += max(1, n.MaxVisits)
		if n.Compensate != "" {
			total += max(1, n.MaxVisits)
		}
	}
	return total
}

// Builtin children are fixed two-node plans, never catalog lookups by ID.
func (p *Plan) BuiltinChildren() int {
	total := 0
	for _, n := range p.nodes {
		if (n.Kind == "call" || n.Kind == "map") && !releaseRef.MatchString(n.Uses) {
			count := max(1, n.MaxVisits)
			if n.Kind == "map" {
				count *= MapLimit
			}
			total += count
		}
	}
	return total
}

const MapLimit = 16

// Dependencies returns the maximum invocation count per pinned release.
func (p *Plan) Dependencies() map[string]int {
	refs := map[string]int{}
	for _, n := range p.nodes {
		if (n.Kind == "call" || n.Kind == "map") && releaseRef.MatchString(n.Uses) {
			weight := max(1, n.MaxVisits)
			if n.Kind == "map" {
				weight *= n.Limit
			}
			refs[p.lock[n.Uses]] += weight * (1 + n.Restarts)
			if n.Compensate != "" {
				refs[p.lock[n.Compensate]] += weight
			}
		}
	}
	return refs
}

func (n Node) Timeout() time.Duration {
	if n.Deadline == "" {
		return 24 * time.Hour
	}
	if strings.HasPrefix(n.Deadline, "P") && strings.HasSuffix(n.Deadline, "D") {
		d, e := strconv.Atoi(n.Deadline[1 : len(n.Deadline)-1])
		if e == nil && d > 0 && d <= 365 {
			return time.Duration(d) * 24 * time.Hour
		}
	}
	duration := n.Deadline
	if strings.HasPrefix(duration, "PT") {
		duration = strings.ToLower(duration[2:])
	}
	d, e := time.ParseDuration(duration)
	if e != nil || d > 365*24*time.Hour {
		return 0
	}
	return d
}

func (p *Plan) extension(n Node, profile Profile) ([]string, error) {
	var attrs []string
	var c Contract
	switch n.Kind {
	case "decision", "agent":
		d, ok := profile.Decisions[n.Uses]
		agent, isAgent := profile.Agents[n.Uses]
		if n.Kind == "agent" {
			if !isAgent || ok {
				return nil, n.invalid("/kind", "undeclared or ambiguous agent")
			}
			d, ok = agent, true
		} else if isAgent {
			return nil, n.invalid("/uses", "ambiguous capability")
		}
		_, provider := p.catalog.Providers[n.Uses]
		if !ok || provider || d.Lock == nil || d.Evaluate == nil || len(d.Optional) != 0 {
			return nil, n.invalid("/uses", "unresolved decision")
		}
		digest, err := d.Lock()
		if err != nil || digest == "" || (p.lock[n.Uses] != "" && p.lock[n.Uses] != digest) {
			return nil, n.invalid("/uses", "invalid decision lock")
		}
		d.Contract = d.Contract.snapshot()
		p.decisions[n.Uses] = d
		p.lock[n.Uses] = digest
		c = d.Contract
		attrs = []string{"uses"}
	case "human":
		var ok bool
		if c, ok = profile.Assignments[n.Assign]; !ok {
			return nil, n.invalid("/assign", "unsupported assignment")
		}
		attrs = []string{"assign"}
	case "wait":
		if n.Reply != nil {
			var err error
			if c, err = replyContract(n); err != nil {
				return nil, err
			}
			attrs = []string{"reply", "deadline"}
			break
		}
		var ok bool
		if c, ok = profile.Correlations[n.Correlate]; !ok {
			return nil, n.invalid("/correlate", "unsupported correlation")
		}
		attrs = []string{"correlate", "deadline"}
	case "call", "map":
		if releaseRef.MatchString(n.Uses) {
			if _, ok := profile.Decisions[n.Uses]; ok {
				return nil, n.invalid("/uses", "ambiguous child")
			}
			if _, ok := profile.Agents[n.Uses]; ok {
				return nil, n.invalid("/uses", "ambiguous child")
			}
			p.lock[n.Uses] = strings.TrimPrefix(n.Uses, "release:")
			attrs = []string{"uses", "deadline"}
			c = Contract{Inputs: Ports{"input": "object"}, Outputs: Ports{"result": "object"}, Outcomes: []string{"ok"}}
			if n.Kind == "map" {
				c.Inputs = Ports{"items": "array"}
				c.Outputs = Ports{"results": "array"}
			}
			break
		}
		child, err := Child(p.namespace, n.Uses)
		if _, ambiguous := profile.Decisions[n.Uses]; err != nil || ambiguous {
			return nil, n.invalid("/uses", "unresolved child")
		}
		p.lock[n.Uses] = child.Digest()
		attrs = []string{"uses", "deadline"}
		c = Contract{Inputs: Ports{"text": "string"}, Outputs: taskOutputs(p.catalog, child.Node(child.Start())), Outcomes: []string{"ok"}}
		if n.Kind == "map" {
			c.Inputs = Ports{"items": "array"}
			c.Outputs = Ports{"results": "array"}
		}
	}
	p.contracts[n.ID] = c
	inputs := slices.Sorted(maps.Keys(c.Inputs))
	edges := slices.Clone(c.Outcomes)
	if len(edges) == 0 {
		return nil, n.invalid("/edges", "missing declared outcomes")
	}
	for _, k := range c.Optional {
		if n.Edges[k] != "" {
			edges = append(edges, k)
		}
	}
	if n.Timeout() <= 0 {
		return nil, n.invalid("/deadline", "expected positive duration up to 365 days")
	}
	if len(n.Edges) != len(edges) {
		return nil, n.invalid("/edges", "invalid outcomes", edges...)
	}
	seen := map[string]bool{}
	for _, k := range edges {
		if seen[k] {
			return nil, n.invalid("/edges", "duplicate declared outcome", k)
		}
		seen[k] = true
		if n.Edges[k] == "" {
			return nil, n.invalid("/edges", "missing outcome", k)
		}
	}
	if len(n.Bind) != len(inputs) {
		p.found.add(n.invalid("/bind", "expected declared inputs", inputs...))
		p.found.doubt(n.ID)
	}
	for _, k := range inputs {
		if n.Bind[k] == nil {
			p.found.add(n.invalid(child("/bind", k), "missing input"))
			p.found.doubt(n.ID)
		}
	}
	return attrs, nil
}

func taskOutputs(cat *registry.Catalog, n Node) Ports {
	schema := cat.Providers[n.Uses].Outputs
	outputs := Ports{}
	for _, key := range schema.Required {
		if types := schema.Properties[key].Types.ToStrings(); len(types) == 1 {
			outputs[key] = types[0]
		}
	}
	return outputs
}

// Intersect predecessor exports to a fixed point. A wait timeout has no receipt.
func (p *Plan) checkExtended(cat *registry.Catalog, ids []string, inputs Ports) error {
	owner, err := p.scopes()
	if err != nil {
		return err
	}
	owned := slices.Sorted(maps.Keys(owner))
	for _, id := range owned {
		b := owner[id]
		if p.nodes[id].Restarts > 0 && !p.nodes[id].Control && b.fork != "" {
			p.found.add(p.nodes[id].invalid("/bind/restarts", "restart requires a sequential root"))
		}
		if p.nodes[id].Compensate != "" && b.fork != "" {
			p.found.add(p.nodes[id].invalid("/bind/compensate", "compensated calls must be sequential"))
		}
	}
	p.early = map[string]bool{}
	for _, id := range owned {
		b := owner[id]
		for b.fork != "" {
			fork := p.nodes[b.fork]
			if p.nodes[fork.Pair].Threshold < len(fork.Edges) {
				if p.nodes[id].Restarts > 0 {
					p.found.add(p.nodes[id].invalid("/bind/restarts", "restart requires an all-of join"))
				}
				p.early[id] = true
				break
			}
			b = owner[b.fork]
		}
	}
	if p.variables != nil {
		if err := p.checkBlocks(owner); err != nil {
			return err
		}
	}
	avail := p.availability(owner)
	p.visible = avail
	for _, id := range ids {
		n := p.nodes[id]
		if avail[id] == nil {
			return n.invalid("/id", "unreachable node")
		}
		if p.variables == nil && n.MaxVisits > 100 {
			return n.invalid("/maxVisits", "maximum 100 visits")
		}
		if n.MaxVisits == 0 {
			seen := map[string]bool{}
			var cyclic func(string) bool
			cyclic = func(at string) bool {
				if seen[at] {
					return false
				}
				seen[at] = true
				for _, to := range p.nodes[at].Edges {
					if to == id || cyclic(to) {
						return true
					}
				}
				return false
			}
			if cyclic(id) {
				return n.invalid("/maxVisits", "cycle requires a finite visit budget")
			}
		}
		if n.Control && (n.Kind == "call" || n.Kind == "map") {
			// What the child binding is checked against has a problem of its
			// own, recorded where the node is read.
			if !p.found.nodes[id] {
				p.found.add(p.bindChild(n))
			}
			continue
		}
		if n.Typed && n.Kind == "end" && n.Outcome == "COMPLETED" {
			p.captureExports(n)
		}
		if n.Control && (control.IsStep(n.Kind) || n.Kind == "join") {
			if !controlEdges(n) {
				return n.invalid("/bind", "invalid control expression, edge set or variable scope")
			}
			p.checkControl(n)
			continue
		}
		if p.data != nil {
			p.bindData(n, avail[id])
			continue
		}
		if n.Kind == "task" {
			p.bind(cat, n, avail[id])
			continue
		}
		for _, key := range slices.Sorted(maps.Keys(n.Bind)) {
			value := n.Bind[key]
			expected, declared := p.contracts[id].Inputs[key]
			if n.Kind != "end" && !declared {
				p.found.add(n.invalid(child("/bind", key), "undeclared input", slices.Sorted(maps.Keys(p.contracts[id].Inputs))...))
				continue
			}
			s, _ := value.(string)
			if !strings.HasPrefix(s, "$") || strings.HasPrefix(s, "$$") {
				if n.Kind != "end" && !matches(expected, value) {
					p.found.add(n.invalid(child("/bind", key), "invalid literal"))
				}
				continue
			}
			parts := strings.Split(s, ".")
			var typ string
			switch {
			case s == "$input" && (expected == "object" || n.Kind == "end"):
				typ = "object"
			case len(parts) == 2 && parts[0] == "$input":
				keyName := parts[1]
				typ = inputs[keyName]
				switch keyName {
				case "text":
					typ = "string"
				case "items":
					typ = "array"
				}
				if typ == "" {
					p.found.add(n.invalid(child("/bind", key), "unavailable binding"))
					continue
				}
				p.required[keyName] = typ
			case (len(parts) == 3 || len(parts) == 4) && parts[0] == "$nodes" && parts[2] == "output" && avail[id][parts[1]]:
				typ = "object"
				if len(parts) == 4 {
					source := p.nodes[parts[1]]
					outputs := p.contracts[source.ID].Outputs
					if source.Kind == "task" {
						outputs = taskOutputs(cat, source)
					}
					typ = outputs[parts[3]]
					if typ == "" {
						p.found.add(n.invalid(child("/bind", key), "unknown output"))
						continue
					}
				}
			default:
				p.found.add(n.invalid(child("/bind", key), "unavailable binding"))
				continue
			}
			if n.Kind != "end" && typ != expected {
				p.found.add(n.invalid(child("/bind", key), "incompatible port types"))
				continue
			}
			n.Reads = append(n.Reads, s)
		}
		p.nodes[id] = n
	}
	if p.VisitBudget() > 1024 {
		return p.nodes[p.start].invalid("/maxVisits", "scope budget exceeds 1024")
	}
	return nil
}
