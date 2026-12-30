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
	if issues := p.UpgradeIssues(next, wait, visited); len(issues) > 0 {
		return issues[0]
	}
	return ""
}

// UpgradeIssues returns every incompatible contract once, in the fixed order
// of the checks below and by node ID within a check. The first entry is the
// UpgradeIssue result. Entries hold fixed codes and node IDs, never inputs,
// bindings, pins or other plan or runtime data.
func (p *Plan) UpgradeIssues(next *Plan, wait string, visited map[string]int) []string {
	var issues []string
	reported := map[string]bool{}
	add := func(issue string) {
		if !reported[issue] {
			reported[issue] = true
			issues = append(issues, issue)
		}
	}
	badVersion := p.commonUpgrade(next, add)
	w := p.Node(wait)
	if visited[wait] != 1 {
		add("reentry:" + wait)
	}
	if w.Kind == "wait" {
		if !p.Segmentable() || !next.Segmentable() {
			add("subscription")
		}
	} else if !w.Control || (w.Kind != "call" && w.Kind != "map") {
		add("barrier:" + wait)
	}
	if w.Control {
		if !maps.Equal(p.lock, next.lock) {
			add("capabilities")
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
					add("boundary:" + id)
				}
			}
		}
	}
	// A suffix edit cannot grant a new worker access to an inherited object.
	if !p.permitsReaders(next) {
		add("readers")
	}
	// An unreadable version is already reported as a workflow mismatch.
	if badVersion {
		add("version")
	}
	for _, id := range slices.Sorted(maps.Keys(visited)) {
		before, after := p.Node(id), next.Node(id)
		before.Path, after.Path = "", ""
		if id == wait {
			same := len(before.Edges) == len(after.Edges)
			for label := range before.Edges {
				if after.Edges[label] == "" {
					same = false
				}
			}
			if !same {
				add("node:" + id)
			}
			before.Edges, after.Edges = nil, nil
		}
		if !reflect.DeepEqual(p.links[id], next.links[id]) || before.ID == "" || !reflect.DeepEqual(before, after) || p.lock[before.Uses] != next.lock[after.Uses] {
			add("node:" + id)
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
			add("prefix_reentry")
		}
	}
	return issues
}

func laterVersion(old, next string) bool {
	x, ok := releaseVersion(old)
	y, valid := releaseVersion(next)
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
	return true
}

// UpgradeBaseline is independent of any one run's executed prefix.
func (p *Plan) UpgradeBaseline(next *Plan) []string {
	issues := []string{}
	badVersion := p.commonUpgrade(next, func(code string) { issues = append(issues, code) })
	if !p.permitsReaders(next) {
		issues = append(issues, "readers")
	}
	if badVersion {
		issues = append(issues, "version")
	}
	return issues
}

func (p *Plan) commonUpgrade(next *Plan, add func(string)) bool {
	var a, b struct{ Name, Version string }
	decoded := json.Unmarshal(p.graph, &a) == nil && json.Unmarshal(next.graph, &b) == nil
	if p.Namespace() != next.Namespace() || p.start != next.start || !decoded || a.Name != b.Name {
		add("workflow")
	}
	if !reflect.DeepEqual(p.data, next.data) || !reflect.DeepEqual(p.required, next.required) {
		add("input_schema")
	}
	if !reflect.DeepEqual(p.variables, next.variables) {
		add("variables")
	}

	return decoded && !laterVersion(a.Version, b.Version)
}
