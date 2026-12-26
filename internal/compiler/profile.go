package compiler

import (
	"errors"
	"maps"
	"slices"
)

// Profile is supplied by trusted application code, never decoded from a workflow.
// Only decisions referenced by the compiled graph are retained for execution.
type Profile struct {
	Inputs                    Ports
	Assignments, Correlations map[string]Contract
	Decisions                 map[string]Decision
	// Agents are trusted pure, bounded local plans. Never perform I/O in a reducer.
	Agents map[string]Decision
}

type Ports map[string]string
type Contract struct {
	Inputs, Outputs    Ports
	Outcomes, Optional []string
}
type Decision struct {
	Contract
	Lock     func() (string, error)
	Evaluate func(map[string]any) (string, map[string]any, error)
}

func (c Contract) snapshot() Contract {
	return Contract{maps.Clone(c.Inputs), maps.Clone(c.Outputs), slices.Clone(c.Outcomes), slices.Clone(c.Optional)}
}

func matches(typ string, v any) bool {
	switch value := v.(type) {
	case map[string]any:
		return typ == "object" && value != nil
	case string:
		return typ == "string" && value != ""
	case bool:
		return typ == "boolean"
	case []any:
		return typ == "array" && value != nil
	case []string:
		return typ == "array" && value != nil
	}
	return false
}

func (ports Ports) accepts(values map[string]any) bool {
	for k, typ := range ports {
		if !matches(typ, values[k]) {
			return false
		}
	}
	return true
}

// Evaluate rechecks the pinned implementation and both sides of its contract.
func (p *Plan) Evaluate(uses string, input map[string]any) (string, map[string]any, error) {
	blocked := errors.New("DECISION_BLOCKED")
	d, ok := p.decisions[uses]
	if !ok || len(input) != len(d.Inputs) || !d.Inputs.accepts(input) {
		return "", nil, blocked
	}
	digest, err := d.Lock()
	if err != nil || digest == "" || digest != p.lock[uses] {
		return "", nil, blocked
	}
	edge, out, err := d.Evaluate(input)
	if err != nil || !slices.Contains(d.Outcomes, edge) || len(out) != len(d.Outputs) || !d.Outputs.accepts(out) {
		return "", nil, blocked
	}
	return edge, out, nil
}
