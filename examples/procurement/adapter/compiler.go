// Package adapter wires the legacy development application into the workflow reader.
package adapter

import (
	"example.com/tessora/examples/procurement"
	"example.com/tessora/examples/procurement/decision"
	"example.com/tessora/internal/compiler"
)

func Compile(src []byte) (*compiler.Plan, error) {
	human := compiler.Contract{
		Inputs:   compiler.Ports{"amount": "string", "currency": "string"},
		Outputs:  compiler.Ports{"action": "string"},
		Outcomes: []string{"approve"}, Optional: []string{"return", "reject"},
	}
	profile := compiler.Profile{
		Inputs:      compiler.Ports{"amount": "string", "currency": "string", "role": "string", procurement.Correlation: "string", "bids": "array", "overrun": "boolean", "restricted": "boolean", "software": "boolean"},
		Assignments: map[string]compiler.Contract{"managerOfRequester": human, "procurementGroup": human},
		Correlations: map[string]compiler.Contract{procurement.Correlation: {
			Inputs: compiler.Ports{procurement.Correlation: "string"}, Outputs: compiler.Ports{"receipt": "string"}, Outcomes: []string{"received", "timeout"},
		}},
		Decisions: map[string]compiler.Decision{},
	}
	for _, id := range []string{decision.Award, decision.Route, decision.Supplement} {
		keys, edges := decision.Ports(id)
		inputs := compiler.Ports{}
		for _, key := range keys {
			inputs[key] = profile.Inputs[key]
		}
		outputs := compiler.Ports{"role": "string"}
		if id == decision.Supplement {
			outputs = compiler.Ports{"roles": "array"}
		}
		profile.Decisions[id] = compiler.Decision{
			Contract: compiler.Contract{Inputs: inputs, Outputs: outputs, Outcomes: edges},
			Lock:     func() (string, error) { return decision.Lock(id) },
			Evaluate: func(in map[string]any) (string, map[string]any, error) { return decision.Evaluate(id, in) },
		}
	}
	return compiler.CompileWithProfile(src, profile)
}
