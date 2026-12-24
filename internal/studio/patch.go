// Package studio transforms drafts without creating releases or executing nodes.
package studio

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	"example.com/tessora/internal/compiler"
	"example.com/tessora/internal/registry"
)

type Object = map[string]any
type Edge struct{ Source, Outcome string }
type Operation struct {
	Op, ID, Field, Source, Outcome, OldTarget, Target string
	Value                                             any
	Node                                              Object
	Incoming                                          []Edge
}

func index(nodes []any) map[string]Object {
	by := map[string]Object{}
	for _, v := range nodes {
		n, _ := v.(Object)
		id, _ := n["id"].(string)
		by[id] = n
	}
	return by
}

// Patch owns its input (freshly decoded under the draft lock). All operations
// may reference earlier edits. Compilation happens once on the final graph.
func Patch(graph Object, ops []Operation) error {
	nodes, _ := graph["nodes"].([]any)
	by := index(nodes)
	for k, o := range ops {
		bad := &compiler.Diagnostic{Code: "INVALID_PATCH", Pointer: fmt.Sprintf("/operations/%d", k), Node: o.ID, Message: "check node identity, incoming edges and old target"}
		redirect := func(e Edge, old, to string) bool {
			edges, _ := by[e.Source]["edges"].(Object)
			if old == "" || to == "" || old == to || edges[e.Outcome] != old {
				return false
			}
			edges[e.Outcome] = to
			return true
		}
		n := by[o.ID]
		switch o.Op {
		case "addNode", "insertBefore":
			id, _ := o.Node["id"].(string)
			if id == "" || by[id] != nil {
				return bad
			}
			if o.Op == "insertBefore" {
				if n == nil || len(o.Incoming) == 0 {
					return bad
				}
				edges, _ := o.Node["edges"].(Object)
				if len(edges) != 1 || edges["ok"] != o.ID {
					return bad
				}
				for _, e := range o.Incoming {
					if !redirect(e, o.ID, id) {
						return bad
					}
				}
			}
			nodes = append(nodes, o.Node)
			by[id] = o.Node
		case "redirectEdge":
			if !redirect(Edge{o.Source, o.Outcome}, o.OldTarget, o.Target) {
				return bad
			}
		case "removeNode":
			if n == nil {
				return bad
			}
			nodes = slices.DeleteFunc(nodes, func(v any) bool { return v.(Object)["id"] == o.ID })
			delete(by, o.ID)
		case "setBinding":
			if n == nil || o.Field == "" {
				return bad
			}
			b, _ := n["bind"].(Object)
			if b == nil {
				b = Object{}
				n["bind"] = b
			}
			b[o.Field] = o.Value
		default:
			return bad
		}
	}
	graph["nodes"] = nodes
	return nil
}

func snapshot(g Object) map[string]string {
	nodes, _ := g["nodes"].([]any)
	out := map[string]string{}
	for id, n := range index(nodes) {
		out[id], _ = registry.Digest(n)
	}
	return out
}

func Candidate(g Object, ops []Operation) (*compiler.Plan, Object, error) {
	return CandidateWithCompiler(g, ops, compiler.Compile)
}

// CandidateWithCompiler uses the same trusted profile for both validation passes.
func CandidateWithCompiler(g Object, ops []Operation, compile func([]byte) (*compiler.Plan, error)) (*compiler.Plan, Object, error) {
	before := snapshot(g)
	if err := Patch(g, ops); err != nil {
		return nil, nil, err
	}
	raw, err := json.Marshal(g)
	if err != nil {
		return nil, nil, err
	}
	plan, err := compile(raw)
	if err != nil {
		return nil, nil, err
	}
	again, err := compile(plan.Graph())
	if err != nil || again.Digest() != plan.Digest() {
		return nil, nil, &compiler.Diagnostic{Code: "ROUND_TRIP_FAILED", Message: "graph changed during serialization"}
	}
	after := snapshot(g)
	delta := map[string]string{}
	for id, prev := range before {
		if after[id] == "" {
			delta[id] = "removed"
		} else if after[id] != prev {
			delta[id] = "changed"
		}
	}
	for id := range after {
		if before[id] == "" {
			delta[id] = "added"
		}
	}
	// The editable M1 profile admits only built-in pure capabilities.
	return plan, Object{"nodes": delta, "dependencies": slices.Sorted(maps.Keys(plan.Lock())), "credentials": []string{}, "permissions": []string{}, "models": []string{}, "costMicroUSD": 0}, nil
}
