package compiler

import (
	"encoding/json"
	"maps"
	"reflect"
	"slices"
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
	return p.UpgradeIssue(next, wait, visited) == ""
}

// UpgradeIssue returns the first incompatible contract, never runtime data.
func (p *Plan) UpgradeIssue(next *Plan, wait string, visited map[string]int) string {
	var a, b struct{ Name, Version string }
	if p.Namespace() != next.Namespace() || p.start != next.start || json.Unmarshal(p.graph, &a) != nil || json.Unmarshal(next.graph, &b) != nil || a.Name != b.Name {
		return "workflow"
	}
	if !reflect.DeepEqual(p.data, next.data) || !reflect.DeepEqual(p.required, next.required) {
		return "input_schema"
	}
	if !reflect.DeepEqual(p.variables, next.variables) {
		return "variables"
	}
	w := p.Node(wait)
	if visited[wait] != 1 {
		return "reentry:" + wait
	}
	if w.Kind == "wait" {
		if !p.Segmentable() || !next.Segmentable() {
			return "subscription"
		}
	} else if !w.Control || (w.Kind != "call" && w.Kind != "map") {
		return "barrier:" + wait
	}
	if w.Control {
		if !maps.Equal(p.lock, next.lock) {
			return "capabilities"
		}
		// Pin both sides of every child, approval and compensation boundary,
		// even in the future suffix. A new version can still edit pure logic.
		for _, plan := range []*Plan{p, next} {
			for _, id := range slices.Sorted(maps.Keys(plan.nodes)) {
				n := plan.Node(id)
				if id == wait || (n.Kind != "human" && n.Kind != "call" && n.Kind != "map" && n.Kind != "wait") {
					continue
				}
				x, y := p.Node(id), next.Node(id)
				x.Path, y.Path = "", ""
				if !reflect.DeepEqual(x, y) {
					return "boundary:" + id
				}
			}
		}
	}
	// A suffix edit cannot grant a new worker access to an inherited object.
	if !p.permitsReaders(next) {
		return "readers"
	}
	x, ok := releaseVersion(a.Version)
	y, valid := releaseVersion(b.Version)
	if !ok || !valid || x == y {
		return "version"
	}
	for i := range x {
		if y[i] < x[i] {
			return "version"
		}
		if y[i] > x[i] {
			break
		}
	}
	for _, id := range slices.Sorted(maps.Keys(visited)) {
		before, after := p.Node(id), next.Node(id)
		before.Path, after.Path = "", ""
		if id == wait {
			if len(before.Edges) != len(after.Edges) {
				return "node:" + id
			}
			for label := range before.Edges {
				if after.Edges[label] == "" {
					return "node:" + id
				}
			}
			before.Edges, after.Edges = nil, nil
		}
		if !reflect.DeepEqual(p.links[id], next.links[id]) || before.ID == "" || !reflect.DeepEqual(before, after) || p.lock[before.Uses] != next.lock[after.Uses] {
			return "node:" + id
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
			return "prefix_reentry"
		}
	}
	return ""
}
