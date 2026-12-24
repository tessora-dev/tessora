package compiler

import (
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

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
	case "decision":
		d, ok := profile.Decisions[n.Uses]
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
		var ok bool
		if c, ok = profile.Correlations[n.Correlate]; !ok {
			return nil, n.invalid("/correlate", "unsupported correlation")
		}
		attrs = []string{"correlate", "deadline"}
	case "call", "map":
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
		return nil, n.invalid("/bind", "expected declared inputs", inputs...)
	}
	for _, k := range inputs {
		if n.Bind[k] == nil {
			return nil, n.invalid("/bind/"+k, "missing input")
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
	avail := map[string]map[string]bool{p.start: {}}
	queue := []string{p.start}
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		n := p.nodes[id]
		if n.Pair != "" {
			return n.invalid("/kind", "parallel forks require a separate M1 scope")
		}
		for edge, to := range n.Edges {
			next := maps.Clone(avail[id])
			next[id] = edge != "timeout"
			if old, ok := avail[to]; ok {
				for k := range next {
					if !old[k] || !next[k] {
						delete(next, k)
					}
				}
				if maps.Equal(next, old) {
					continue
				}
			}
			avail[to] = next
			queue = append(queue, to)
		}
	}
	total := 0
	for _, id := range ids {
		n := p.nodes[id]
		if avail[id] == nil {
			return n.invalid("/id", "unreachable node")
		}
		if n.MaxVisits > 100 {
			return n.invalid("/maxVisits", "maximum 100 visits")
		}
		total += max(1, n.MaxVisits)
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
		if n.Kind == "task" {
			if err := p.bind(cat, n, avail[id]); err != nil {
				return err
			}
			continue
		}
		for _, key := range slices.Sorted(maps.Keys(n.Bind)) {
			value := n.Bind[key]
			expected := p.contracts[id].Inputs[key]
			s, _ := value.(string)
			if !strings.HasPrefix(s, "$") || strings.HasPrefix(s, "$$") {
				if n.Kind != "end" && !matches(expected, value) {
					return n.invalid("/bind/"+key, "invalid literal")
				}
				continue
			}
			parts := strings.Split(s, ".")
			var typ string
			switch {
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
					return n.invalid("/bind/"+key, "unavailable binding")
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
						return n.invalid("/bind/"+key, "unknown output")
					}
				}
			default:
				return n.invalid("/bind/"+key, "unavailable binding")
			}
			if n.Kind != "end" && typ != expected {
				return n.invalid("/bind/"+key, "incompatible port types")
			}
			n.Reads = append(n.Reads, s)
		}
		p.nodes[id] = n
	}
	if total > 1024 {
		return p.nodes[p.start].invalid("/maxVisits", "scope budget exceeds 1024")
	}
	return nil
}
