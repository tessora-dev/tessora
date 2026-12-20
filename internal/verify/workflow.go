package verify

import (
	"fmt"
	"path"
	"slices"
	"strings"
)

// Report the earliest declared node in a cycle, regardless of map order.
func invalidGraph(nodes []any) string {
	byID := map[any]int{}
	for i, raw := range nodes {
		id := raw.(object)["id"]
		if _, exists := byID[id]; exists {
			return fmt.Sprintf("/nodes/%d/id", i)
		}
		byID[id] = i
	}
	edges := make([][]int, len(nodes))
	for i, raw := range nodes {
		for j, id := range raw.(object)["needs"].([]any) {
			parent, ok := byID[id]
			if !ok {
				return fmt.Sprintf("/nodes/%d/needs/%d", i, j)
			}
			edges[i] = append(edges[i], parent)
		}
	}
	for i := range nodes {
		stack := slices.Clone(edges[i])
		seen := make(map[int]bool)
		for len(stack) > 0 {
			at := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if at == i {
				return fmt.Sprintf("/nodes/%d/needs", i)
			}
			if !seen[at] {
				seen[at] = true
				stack = append(stack, edges[at]...)
			}
		}
	}
	return ""
}

// Resolve the published dependencies of the unmodified control. Never use
// the candidate's own pin claims to select its approval or budget policy.
func (c negativeContext) releasePins() object {
	dir := path.Dir(c.control)
	source := hash(c.get(c.control))
	for name := range c.files {
		if path.Dir(name) != dir || !strings.HasSuffix(name, "release.json") {
			continue
		}
		release := c.obj(name)
		if payload, ok := release["payload"].(object); ok {
			release = payload
		}
		if release["source"] == source {
			return release["pins"].(object)
		}
	}
	require(false, "release_dependencies")
	return nil
}

func (c negativeContext) workflow(i object) string {
	nodes := i["nodes"].([]any)
	if ptr := invalidGraph(nodes); ptr != "" {
		return ptr
	}
	pins := c.releasePins()
	index := map[any]object{}
	var start, end any
	for j, raw := range nodes {
		node := raw.(object)
		index[node["id"]] = node
		switch node["kind"] {
		case "start":
			if start != nil {
				return fmt.Sprintf("/nodes/%d/kind", j)
			}
			start = node["id"]
		case "end":
			if end != nil {
				return fmt.Sprintf("/nodes/%d/kind", j)
			}
			end = node["id"]
		}
	}
	if start == nil || end == nil {
		return "/nodes"
	}
	// The graph is acyclic at this point.
	ancestors := func(id any) map[any]bool {
		seen := map[any]bool{}
		todo := []any{id}
		for len(todo) > 0 {
			at := todo[len(todo)-1]
			todo = todo[:len(todo)-1]
			for _, parent := range index[at]["needs"].([]any) {
				if !seen[parent] {
					seen[parent] = true
					todo = append(todo, parent)
				}
			}
		}
		return seen
	}
	used := map[any]bool{}
	for j, raw := range nodes {
		node := raw.(object)
		prefix := fmt.Sprintf("/nodes/%d", j)
		id := node["id"]
		needs := node["needs"].([]any)
		prev := ancestors(id)
		if id != start && !prev[start] {
			return prefix + "/needs"
		}
		if dest := node["returnTo"]; dest != nil && !prev[dest] {
			return prefix + "/returnTo"
		}
		for _, k := range []string{"budget", "child"} {
			if name, ok := node[k].(string); ok && pins[name] == nil {
				return prefix + "/" + k
			}
		}
		if input, ok := node["input"].(string); ok && input != "input" {
			parts := strings.Split(input, ".")
			if len(parts) < 2 || parts[0] != "steps" || !prev[parts[1]] {
				return prefix + "/input"
			}
		}
		switch node["kind"] {
		case "choice":
			routes := node["routes"].(object)
			targets := map[any]bool{}
			for route, target := range routes {
				if index[target] == nil {
					return prefix + "/routes/" + route
				}
				targets[target] = true
			}
			for _, other := range nodes {
				n := other.(object)
				if slices.Contains(n["needs"].([]any), id) && !targets[n["id"]] {
					return prefix + "/routes"
				}
			}
		case "merge":
			choice := index[node["choice"]]
			if choice["kind"] != "choice" || !prev[node["choice"]] {
				return prefix + "/choice"
			}
			routes := choice["routes"].(object)
			if len(needs) != len(routes) {
				return prefix + "/needs"
			}
			for _, target := range routes {
				if !slices.Contains(needs, target) {
					return prefix + "/needs"
				}
			}
		case "invoke":
			binding := c.obj(path.Join(path.Dir(c.control), node["binding"].(string)+"-binding.json"))
			require(hash(binding) == pins[node["binding"].(string)], "binding_dependency")
			if binding["effect"] == "protected" {
				grant := node["approval"]
				if used[grant] || !prev[grant] || (index[grant]["kind"] != "human" && index[grant]["kind"] != "merge") {
					return prefix + "/approval"
				}
				used[grant] = true
			}
		}
		if node["kind"] != "merge" && len(needs) > 1 {
			for k, other := range needs {
				if k > 0 && ancestors(other)[needs[0]] {
					return fmt.Sprintf("%s/needs/%d", prefix, k)
				}
			}
		}
	}
	reachesEnd := ancestors(end)
	for j, raw := range nodes {
		id := raw.(object)["id"]
		if id != end && !reachesEnd[id] {
			return fmt.Sprintf("/nodes/%d", j)
		}
	}
	return ""
}
