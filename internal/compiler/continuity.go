package compiler

import (
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
)

// Segmentable is a closed profile. The catalog admits only pure, permissionless
// worker capabilities. No approvals, provider operations or nested executions.
func (p *Plan) Segmentable() bool {
	for _, n := range p.nodes {
		switch n.Kind {
		case "task":
			if p.lock[n.Uses] == "" || strings.HasPrefix(n.Uses, "agent.") || strings.HasPrefix(n.Uses, "effect.") {
				return false
			}
		case "fork", "end", "wait", "if", "switch", "set", "while", "doWhile", "forEach", "break", "continue":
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

func releaseVersion(s string) ([3]uint64, bool) {
	var v [3]uint64
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return v, false
	}
	for i, p := range parts {
		n, err := strconv.ParseUint(p, 10, 32)
		if err != nil || strconv.FormatUint(n, 10) != p {
			return v, false
		}
		v[i] = n
	}
	return v, true
}

// A migration may replace the suffix after the checkpoint, never its
// subscription, already consumed edges, input contract or executed prefix.
func (p *Plan) CanUpgrade(next *Plan, wait string, visited map[string]int) bool {
	var a, b struct{ Name, Version string }
	if p.variables != nil || next.variables != nil || !p.Segmentable() || !next.Segmentable() || p.Namespace() != next.Namespace() || p.start != next.start ||
		!reflect.DeepEqual(p.data, next.data) || !reflect.DeepEqual(p.required, next.required) || p.Node(wait).Kind != "wait" || visited[wait] != 1 ||
		json.Unmarshal(p.graph, &a) != nil || json.Unmarshal(next.graph, &b) != nil || a.Name != b.Name {
		return false
	}
	// A suffix edit cannot grant a new worker access to an inherited object.
	if !p.permitsReaders(next) {
		return false
	}
	x, ok := releaseVersion(a.Version)
	y, valid := releaseVersion(b.Version)
	if !ok || !valid || x == y {
		return false
	}
	for i := range x {
		if y[i] < x[i] {
			return false
		}
		if y[i] > x[i] {
			break
		}
	}
	for id := range visited {
		before, after := p.Node(id), next.Node(id)
		before.Path, after.Path = "", ""
		if id == wait {
			if len(before.Edges) != len(after.Edges) {
				return false
			}
			for label := range before.Edges {
				if after.Edges[label] == "" {
					return false
				}
			}
			before.Edges, after.Edges = nil, nil
		}
		if before.ID == "" || !reflect.DeepEqual(before, after) || p.lock[before.Uses] != next.lock[after.Uses] {
			return false
		}
	}
	seen := map[string]bool{}
	var fresh func(string) bool
	fresh = func(id string) bool {
		if visited[id] != 0 {
			return false
		}
		if seen[id] {
			return true
		}
		seen[id] = true
		for _, to := range next.nodes[id].Edges {
			if !fresh(to) {
				return false
			}
		}
		return true
	}
	for _, to := range next.nodes[wait].Edges {
		if !fresh(to) {
			return false
		}
	}
	return true
}
