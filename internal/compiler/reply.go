package compiler

import (
	"maps"
	"slices"

	"example.com/tessora/sdk/go/pack"
)

// replyContract reads the declaration of a wait that an outside system
// answers. Its outcomes are the ones a role may answer with, and timeout,
// which only the deadline takes. Its output has the port types of a task.
func replyContract(n Node) (Contract, error) {
	if n.Correlate != "" {
		return Contract{}, n.invalid("/correlate", "a wait has a correlation or a reply, not both")
	}
	c := Contract{Inputs: Ports{}, Outputs: Ports{}, Outcomes: []string{"timeout"}}
	for _, role := range slices.Sorted(maps.Keys(n.Reply.Roles)) {
		named := map[string]bool{}
		for _, outcome := range n.Reply.Roles[role] {
			if outcome == "timeout" || named[outcome] {
				return Contract{}, n.invalid("/reply/roles/"+role, "timeout belongs to the deadline, and an outcome is named once")
			}
			named[outcome] = true
			if !slices.Contains(c.Outcomes, outcome) {
				c.Outcomes = append(c.Outcomes, outcome)
			}
		}
		if len(named) == 0 {
			return Contract{}, n.invalid("/reply/roles/"+role, "expected at least one outcome")
		}
	}
	slices.Sort(c.Outcomes)
	if len(c.Outcomes) < 2 {
		return Contract{}, n.invalid("/reply/roles", "expected a role and an outcome")
	}
	for _, key := range slices.Sorted(maps.Keys(n.Reply.Output)) {
		shape, ok := pack.ParsePort(n.Reply.Output[key])
		if !ok || shape.Type == "artifact" {
			return Contract{}, n.invalid("/reply/output/"+key, "expected a port type other than artifact")
		}
		c.Outputs[key] = n.Reply.Output[key]
	}
	return c, nil
}

// AcceptsReply checks an answer to a waiting visit of this node against the
// node's declaration: the role may answer with this outcome, and the data has
// exactly the declared fields with the declared types. It returns the data in
// its normal form.
func (n Node) AcceptsReply(role, outcome string, out map[string]any) (map[string]any, string) {
	if n.Kind != "wait" || n.Reply == nil {
		return nil, "node"
	}
	if role == "" || !slices.Contains(n.Reply.Roles[role], outcome) || n.Edges[outcome] == "" {
		return nil, "role"
	}
	if len(out) != len(n.Reply.Output) {
		return nil, "contract"
	}
	normal := make(map[string]any, len(out))
	for key, port := range n.Reply.Output {
		shape, ok := pack.ParsePort(port)
		value, present := out[key]
		if !ok || !present {
			return nil, "contract"
		}
		if normal[key], ok = shape.Normalize(value); !ok {
			return nil, "contract"
		}
	}
	return normal, ""
}
