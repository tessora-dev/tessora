// Package extension is an optional read-only procurement task.
// It chooses a role. It cannot approve a request or initiate an order.
package extension

import (
	"context"
	"encoding/json"
	"errors"
	"example.com/tessora/sdk/go/pack"
	"slices"
	"strconv"
)

type Rule struct {
	MinInclusive uint64
	MaxExclusive *uint64
	Role         string
}
type Table struct {
	ID, Currency, HitPolicy string
	Rules                   []Rule
}

var Blocked = errors.New("DECISION_BLOCKED")

var roles = []string{"none", "head", "executive"}

func (t Table) Unique(amount, currency string) (string, error) {
	n, err := strconv.ParseUint(amount, 10, 64)
	if err != nil || strconv.FormatUint(n, 10) != amount || currency != "TWD" || currency != t.Currency {
		return "", Blocked
	}
	role := ""
	for _, r := range t.Rules {
		if n >= r.MinInclusive && (r.MaxExclusive == nil || n < *r.MaxExclusive) {
			if role != "" || !slices.Contains(roles, r.Role) {
				return "", Blocked
			}
			role = r.Role
		}
	}
	if role == "" {
		return "", Blocked
	}
	return role, nil
}

func Task() pack.Task {
	return pack.Task{Uses: "purchasing.award@1.0.0", Effect: "pure", Inputs: pack.Ports{"amount": "string", "currency": "string"}, Outputs: pack.Ports{"role": "string"}}
}
func Handler(raw []byte) (func(context.Context, map[string]any) (map[string]any, error), error) {
	var t Table
	if json.Unmarshal(raw, &t) != nil || t.ID != "procurement.award@1.0.0" || t.HitPolicy != "UNIQUE" {
		return nil, Blocked
	}
	return func(_ context.Context, in map[string]any) (map[string]any, error) {
		amount, _ := in["amount"].(string)
		currency, _ := in["currency"].(string)
		role, e := t.Unique(amount, currency)
		if e != nil || len(in) != 2 {
			return nil, Blocked
		}
		return map[string]any{"role": role}, nil
	}, nil
}
