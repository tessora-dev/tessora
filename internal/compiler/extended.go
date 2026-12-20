package compiler

import (
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"example.com/tessora/examples/procurement"
	"example.com/tessora/examples/procurement/decision"
	"example.com/tessora/internal/registry"
)

// Child definitions are namespace-local and pinned transitively to their pure provider.
func Child(ns, uses string) (*Plan, error) {
	if uses != "lab.echo@1.0.0" && uses != "lab.length@1.0.0" {
		return nil, decision.Blocked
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

func (p *Plan) extension(n Node) ([]string, error) {
	var attrs, inputs []string
	edges := []string{"ok"}
	switch n.Kind {
	case "decision":
		d, err := decision.Lock(n.Uses)
		if err != nil {
			return nil, n.invalid("/uses", "unresolved decision")
		}
		p.lock[n.Uses] = d
		attrs = []string{"uses"}
		inputs, edges = decision.Ports(n.Uses)
	case "human":
		if !procurement.Assignment(n.Assign) {
			return nil, n.invalid("/assign", "unsupported assignment")
		}
		attrs = []string{"assign"}
		inputs = []string{"amount", "currency"}
		edges = []string{"approve"}
		for _, k := range []string{"return", "reject"} {
			if n.Edges[k] != "" {
				edges = append(edges, k)
			}
		}
	case "wait":
		if n.Correlate != procurement.Correlation {
			return nil, n.invalid("/correlate", "expected poId")
		}
		attrs = []string{"correlate", "deadline"}
		inputs = []string{procurement.Correlation}
		edges = []string{"received", "timeout"}
	case "call", "map":
		child, err := Child(p.namespace, n.Uses)
		if err != nil {
			return nil, n.invalid("/uses", "unresolved child")
		}
		p.lock[n.Uses] = child.Digest()
		attrs = []string{"uses", "deadline"}
		inputs = []string{"text"}
		if n.Kind == "map" {
			inputs = []string{"items"}
		}
	}
	if n.Timeout() <= 0 {
		return nil, n.invalid("/deadline", "expected positive duration up to 365 days")
	}
	if len(n.Edges) != len(edges) {
		return nil, n.invalid("/edges", "invalid outcomes", edges...)
	}
	for _, k := range edges {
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

func (n Node) port() string {
	switch n.Kind {
	case "decision":
		if n.Uses == decision.Supplement {
			return "roles"
		}
		return "role"
	case "human":
		return "action"
	case "wait":
		return "receipt"
	case "map":
		return "results"
	case "call", "task":
		if strings.Contains(n.Uses, "length") {
			return "length"
		}
		return "text"
	}
	return ""
}

// Intersect predecessor exports to a fixed point. A wait timeout has no receipt.
func (p *Plan) checkExtended(cat *registry.Catalog, ids []string) error {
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
			s, ok := n.Bind[key].(string)
			if !ok {
				_, boolean := n.Bind[key].(bool)
				_, list := n.Bind[key].([]any)
				if n.Kind != "end" && !(boolean && n.Uses == decision.Supplement) && !(list && n.Kind == "map") {
					return n.invalid("/bind/"+key, "invalid literal")
				}
				continue
			}
			if !strings.HasPrefix(s, "$") || strings.HasPrefix(s, "$$") {
				if n.Kind == "map" || n.Uses == decision.Supplement || n.Kind != "end" && s == "" {
					return n.invalid("/bind/"+key, "invalid literal")
				}
				continue
			}
			parts := strings.Split(s, ".")
			port := parts[len(parts)-1]
			switch {
			case len(parts) == 2 && parts[0] == "$input" && slices.Contains([]string{"text", "amount", "currency", "role", "poId", "items", "bids", "overrun", "restricted", "software"}, parts[1]):
			case (len(parts) == 3 || len(parts) == 4) && parts[0] == "$nodes" && parts[2] == "output" && avail[id][parts[1]]:
				if len(parts) == 4 && parts[3] != p.nodes[parts[1]].port() {
					return n.invalid("/bind/"+key, "unknown output")
				}
			default:
				return n.invalid("/bind/"+key, "unavailable binding")
			}
			if n.Kind != "end" {
				typ := "string"
				if parts[0] == "$nodes" && len(parts) == 3 {
					typ = "object"
				} else {
					switch port {
					case "bids", "items", "results", "roles":
						typ = "array"
					case "overrun", "restricted", "software":
						typ = "boolean"
					case "length":
						typ = "integer"
					}
				}
				expected := "string"
				if n.Kind == "map" {
					expected = "array"
				} else if n.Uses == decision.Supplement {
					expected = "boolean"
				}
				if typ != expected {
					return n.invalid("/bind/"+key, "incompatible port types")
				}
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

// Evaluate dispatches only the decision pinned by this legacy plan.
func (p *Plan) Evaluate(uses string, input map[string]any) (string, map[string]any, error) {
	digest, e := decision.Lock(uses)
	if e != nil || digest != p.lock[uses] {
		return "", nil, decision.Blocked
	}
	return decision.Evaluate(uses, input)
}
