package pack

import (
	"example.com/tessora/examples/maintenance/extension"
	"strconv"
	"strings"

	"example.com/tessora/internal/compiler"
	"example.com/tessora/internal/registry"
)

const inspection = "maintenance.inspection@1.0.0"

func profile(current, withAgent bool) compiler.Profile {
	contract := compiler.Contract{
		Inputs:   compiler.Ports{"defect": "boolean"},
		Outputs:  compiler.Ports{"action": "string"},
		Outcomes: []string{"pass", "hold"},
	}
	// Both evaluation and the lock use the same two exhaustive boolean rows.
	rows := extension.Rows()
	p := compiler.Profile{
		Inputs: compiler.Ports{"defect": "boolean"},
		Decisions: map[string]compiler.Decision{
			inspection: {
				Contract: contract,
				Lock: func() (string, error) {
					return registry.Digest(map[string]any{"uses": inspection, "contract": contract, "rows": rows})
				},
				Evaluate: func(in map[string]any) (string, map[string]any, error) {
					action := rows[strconv.FormatBool(in["defect"].(bool))]
					return action, map[string]any{"action": action}, nil
				},
			},
		},
	}
	if withAgent {
		// This local agent proposes a priority only. It cannot invoke tools or approve a case.
		const triage = "maintenance.triage@1.0.0"
		const flag = "urgent:"
		c := compiler.Contract{Inputs: compiler.Ports{"text": "string"}, Outputs: compiler.Ports{"priority": "string"}, Outcomes: []string{"ok"}}
		p.Agents = map[string]compiler.Decision{triage: {
			Contract: c,
			Lock: func() (string, error) {
				return registry.Digest(map[string]any{"uses": triage, "contract": c, "prefix": flag, "match": "urgent", "default": "routine"})
			},
			Evaluate: func(in map[string]any) (string, map[string]any, error) {
				priority := "routine"
				if strings.HasPrefix(in["text"].(string), flag) {
					priority = "urgent"
				}
				return "ok", map[string]any{"priority": priority}, nil
			},
		}}
	}
	if current {
		const name = "maintenance.inspection@1.1.0"
		ports := compiler.Contract{Inputs: compiler.Ports{"defect": "boolean", "overdue": "boolean"}, Outputs: compiler.Ports{"action": "string"}, Outcomes: []string{"pass", "hold"}}
		table := map[string]string{"false/false": "pass", "false/true": "hold", "true/false": "hold", "true/true": "hold"}
		p.Inputs["overdue"] = "boolean"
		p.Decisions[name] = compiler.Decision{Contract: ports,
			Lock: func() (string, error) {
				return registry.Digest(map[string]any{"uses": name, "contract": ports, "rows": table})
			},
			Evaluate: func(in map[string]any) (string, map[string]any, error) {
				action := table[strconv.FormatBool(in["defect"].(bool))+"/"+strconv.FormatBool(in["overdue"].(bool))]
				return action, map[string]any{"action": action}, nil
			}}
	}
	return p
}
