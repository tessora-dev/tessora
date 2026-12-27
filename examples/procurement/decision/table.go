// Package decision contains the offline, pinned fixture tables.
package decision

import (
	"encoding/json"
	"example.com/tessora/examples/procurement/extension"
	"slices"

	"example.com/tessora/examples"
	"example.com/tessora/internal/registry"
)

const Award = "procurement.award@1.0.0"
const Route = "procurement.route@1.0.0"
const Supplement = "procurement.supplement@1.0.0"

type Rule = extension.Rule
type Table = extension.Table

var Blocked = extension.Blocked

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
