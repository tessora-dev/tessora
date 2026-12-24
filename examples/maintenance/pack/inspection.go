package pack

import (
	"strconv"

	"example.com/tessora/internal/compiler"
	"example.com/tessora/internal/registry"
)

const inspection = "maintenance.inspection@1.0.0"

func compile(src []byte) (*compiler.Plan, error) {
	contract := compiler.Contract{
		Inputs:   compiler.Ports{"defect": "boolean"},
		Outputs:  compiler.Ports{"action": "string"},
		Outcomes: []string{"pass", "hold"},
	}
	// Both evaluation and the lock use the same two exhaustive boolean rows.
	rows := map[string]string{"false": "pass", "true": "hold"}
	return compiler.CompileWithProfile(src, compiler.Profile{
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
	})
}
