package compiler

import (
	"maps"
	"slices"
	"strconv"
	"strings"
)

// A branch must belong to exactly one enclosing fork. Use the predecessor
// label at each join to intersect alternate paths before exporting results.
type branch struct{ fork, label string }

func (p *Plan) scopes() (map[string]branch, error) {
	owner := map[string]branch{}
	arrived := map[branch]bool{}
	var visit func(string, branch) error
	visit = func(id string, b branch) error {
		n := p.nodes[id]
		if n.Kind == "join" {
			if b.fork != n.Pair {
				return n.invalid("/pair", "join entered outside its branch")
			}
			arrived[b] = true
			return nil
		}
		if seen, ok := owner[id]; ok {
			if seen != b {
				return n.invalid("/edges", "overlapping branch or bypassed join")
			}
			return nil
		}
		owner[id] = b
		if n.Kind == "end" && b.fork != "" {
			return n.invalid("/kind", "branch bypasses join")
		}
		if n.Kind == "fork" {
			join := p.nodes[n.Pair]
			owner[join.ID] = b
			need := len(n.Edges)
			switch join.Uses {
			case "", "all":
			case "any":
				need = 1
			default:
				count, ok := strings.CutPrefix(join.Uses, "quorum:")
				x, err := strconv.Atoi(count)
				if !ok || err != nil || strconv.Itoa(x) != count || x < 1 || x > need {
					return join.invalid("/uses", "expected all, any or quorum:N within branch count")
				}
				need = x
			}
			join.Threshold = need
			p.nodes[join.ID] = join
			p.contracts[join.ID] = Contract{Outputs: Ports{"branches": "array"}}
			for _, label := range slices.Sorted(maps.Keys(n.Edges)) {
				sub := branch{id, label}
				if err := visit(n.Edges[label], sub); err != nil {
					return err
				}
				if !arrived[sub] {
					return n.invalid("/edges", "branch cannot reach its join")
				}
			}
			return visit(join.Edges["ok"], b)
		}
		for _, key := range slices.Sorted(maps.Keys(n.Edges)) {
			if err := visit(n.Edges[key], b); err != nil {
				return err
			}
		}
		return nil
	}
	return owner, visit(p.start, branch{})
}

func intersect(old, next map[string]bool) map[string]bool {
	if old != nil {
		for k := range next {
			if !old[k] {
				delete(next, k)
			}
		}
	}
	return next
}

// CheckCancellation excludes application hooks that can start external work
// from losing branches and all children subject to a parent deadline. Tasks come exclusively from the
// catalog of pure, permission-free providers. Agents are pure local readers.
func (p *Plan) CheckCancellation(child bool, startsWork func(string) bool) error {
	for id, n := range p.nodes {
		if child && n.Restarts > 0 && !n.Control {
			return n.invalid("/bind/restarts", "restart requires a root workflow")
		}
		if child && n.Compensate != "" {
			return n.invalid("/bind/compensate", "compensation requires a root workflow")
		}
		if !child && !p.early[id] && !n.Control {
			continue
		}
		if n.Kind == "human" && startsWork(n.Assign) {
			return n.invalid("/assign", "approval can start work outside a cancellable branch")
		}
	}
	return nil
}

// At a partial join no specific branch is guaranteed to win. Only expose
// common predecessors and the selected labels. All-of also exports values
// guaranteed along every path of an individual branch.
func (p *Plan) availability(owner map[string]branch) map[string]map[string]bool {
	avail := map[string]map[string]bool{p.start: {}}
	arrivals := map[branch]map[string]bool{}
	queue := []string{p.start}
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		n := p.nodes[id]
		for edge, to := range n.Edges {
			next := maps.Clone(avail[id])
			delete(next, id)
			if edge != "timeout" {
				next[id] = true
			}
			target := p.nodes[to]
			if target.Kind == "join" {
				b := owner[id]
				if n.Kind == "fork" {
					b = branch{id, edge}
				}
				arrivals[b] = intersect(arrivals[b], next)
				fork := p.nodes[target.Pair]
				var joined map[string]bool
				complete := true
				for label := range fork.Edges {
					values := arrivals[branch{fork.ID, label}]
					if values == nil {
						complete = false
						break
					}
					if joined == nil {
						joined = maps.Clone(values)
					} else if target.Threshold == len(fork.Edges) {
						maps.Copy(joined, values)
					} else {
						joined = intersect(values, joined)
					}
				}
				if !complete {
					continue
				}
				next = joined
			}
			old := avail[to]
			next = intersect(old, next)
			if old != nil && maps.Equal(old, next) {
				continue
			}
			avail[to] = next
			queue = append(queue, to)
		}
	}
	return avail
}
