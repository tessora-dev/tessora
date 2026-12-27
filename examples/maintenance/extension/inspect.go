// Package extension is a pure maintenance task with no Studio dependency.
package extension

import (
	"context"
	"errors"
	"example.com/tessora/sdk/go/pack"
	"strconv"
)

func Task() pack.Task {
	return pack.Task{Uses: "equipment.inspect@1.0.0", Effect: "pure", Inputs: pack.Ports{"defect": "boolean"}, Outputs: pack.Ports{"action": "string"}}
}
func Rows() map[string]string { return map[string]string{"false": "pass", "true": "hold"} }
func Inspect(_ context.Context, in map[string]any) (map[string]any, error) {
	v, ok := in["defect"].(bool)
	if !ok || len(in) != 1 {
		return nil, errors.New("invalid inspection")
	}
	return map[string]any{"action": Rows()[strconv.FormatBool(v)]}, nil
}
