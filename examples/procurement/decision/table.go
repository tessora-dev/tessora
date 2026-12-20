// Package decision contains the offline, pinned fixture tables.
package decision

import (
	"encoding/json"
	"errors"
	"slices"
	"strconv"

	"example.com/tessora/examples"
	"example.com/tessora/internal/registry"
)

const Award = "procurement.award@1.0.0"
const Route = "procurement.route@1.0.0"
const Supplement = "procurement.supplement@1.0.0"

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

func award() Table {
	raw, _ := examples.Manifests.ReadFile("award.json")
	var t Table
	if json.Unmarshal(raw, &t) != nil || t.ID != Award || t.HitPolicy != "UNIQUE" {
		return Table{}
	}
	return t
}

var checks = []struct{ Input, Role string }{{"overrun", "finance"}, {"restricted", "privacy"}, {"software", "legal"}}
var roles = []string{"none", "head", "executive"}

func Lock(id string) (string, error) {
	switch id {
	case Award:
		return registry.Digest(award())
	case Route:
		return registry.Digest(roles)
	case Supplement:
		return registry.Digest(checks)
	}
	return "", Blocked
}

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

func Evaluate(id string, in map[string]any) (string, map[string]any, error) {
	switch id {
	case Award:
		amount, _ := in["amount"].(string)
		currency, _ := in["currency"].(string)
		role, err := award().Unique(amount, currency)
		if err == nil && len(in) == 2 {
			return "ok", map[string]any{"role": role}, nil
		}
	case Route:
		role, _ := in["role"].(string)
		if len(in) == 1 && slices.Contains(roles, role) {
			return role, in, nil
		}
	case Supplement:
		if len(in) != len(checks) {
			break
		}
		result := []string{}
		for _, c := range checks {
			hit, ok := in[c.Input].(bool)
			if !ok {
				return "", nil, Blocked
			}
			if hit && !slices.Contains(result, c.Role) {
				result = append(result, c.Role)
			}
		}
		return "ok", map[string]any{"roles": result}, nil
	}
	return "", nil, Blocked
}

func Ports(id string) (inputs, edges []string) {
	switch id {
	case Award:
		return []string{"amount", "currency"}, []string{"ok"}
	case Route:
		return []string{"role"}, slices.Clone(roles)
	case Supplement:
		return []string{"overrun", "restricted", "software"}, []string{"ok"}
	}
	return nil, nil
}
