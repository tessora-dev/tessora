package studio

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
)

// The offline planner receives an instruction and graph topology. No client,
// credential resolver, database handle or general-purpose tool is available.
const Designer = "tessora.design@1.0.0"

var insertion = regexp.MustCompile(`^(?:add|insert) (?:text\.)?(echo|length) before ([a-z][a-z0-9_]{0,62})\.?$`)

// Topology strips bindings, assignments and layout before planning.
type Topology map[string]map[string]string

func Project(g Object) Topology {
	out := Topology{}
	nodes, _ := g["nodes"].([]any)
	for id, n := range index(nodes) {
		edges := map[string]string{}
		for port, to := range n["edges"].(Object) {
			edges[port] = to.(string)
		}
		out[id] = edges
	}
	return out
}

func Proposal(by Topology, instruction string, allowed map[string]string) (Object, bool) {
	text := strings.ToLower(strings.Join(strings.Fields(instruction), " "))
	match := insertion.FindStringSubmatch(text)
	if match == nil {
		return nil, false
	}
	uses, target := "text."+match[1]+"@1.0.0", match[2]
	if allowed[uses] == "" {
		return nil, false
	}
	incoming := []Object{}
	for _, src := range slices.Sorted(maps.Keys(by)) {
		edges := by[src]
		for _, label := range slices.Sorted(maps.Keys(edges)) {
			if edges[label] == target {
				incoming = append(incoming, Object{"source": src, "outcome": label})
			}
		}
	}
	if len(incoming) == 0 || by[target] == nil {
		return Object{"status": "NEEDS_TARGET", "operations": []Object{}, "diagnostics": []Object{{"pointer": "/instruction", "message": "Select a destination with an incoming control edge."}}}, true
	}
	id := "step_" + match[1]
	for count := 1; by[id] != nil; count++ {
		id = fmt.Sprintf("step_%s_%d", match[1], count)
	}
	node := Object{"id": id, "kind": "task", "uses": uses, "bind": Object{"text": "$input.text"}, "edges": Object{"ok": target}}
	op := Object{"op": "insertBefore", "id": target, "incoming": incoming, "node": node}
	return Object{"status": "PROPOSED", "manifest": allowed[uses], "operations": []Object{op}}, true
}

// An approval or decision cannot be removed, bypassed by redirecting its
// predecessors, or replaced in a multi-operation patch. Changing these
// controls requires a separately reviewed definition.
func PreservesControls(graph Object, ops []Operation) bool {
	nodes, _ := graph["nodes"].([]any)
	for _, v := range nodes {
		n := v.(Object)
		if n["kind"] != "human" && n["kind"] != "decision" {
			continue
		}
		for _, op := range ops {
			if op.Op != "insertBefore" || op.Node["kind"] != "task" {
				return false
			}
		}
		break
	}
	return true
}
