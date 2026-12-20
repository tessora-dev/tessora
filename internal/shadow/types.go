package shadow

import (
	"math"
	"slices"
)

// Only the portable, closed subset consumed by the fork is accepted. A
// nullable port cannot substitute for a non-nullable one, including in arrays.
func portable(v obj, path string) *Diagnostic {
	fail := func() *Diagnostic { return bad("TYPE", path) }
	keys := []string{"type"}
	switch v["type"] {
	case "string":
		keys = append(keys, "pattern")
	case "boolean":
	case "integer":
		keys = append(keys, "minimum", "maximum")
		lo, a := v["minimum"].(float64)
		hi, b := v["maximum"].(float64)
		if !a || !b || lo > hi || lo < -9007199254740991 || hi > 9007199254740991 || lo != math.Trunc(lo) || hi != math.Trunc(hi) {
			return fail()
		}
	case "array":
		keys = append(keys, "items")
		child, _ := v["items"].(obj)
		if d := portable(child, path+"/items"); d != nil {
			return d
		}
	case "object":
		keys = append(keys, "properties", "required", "additionalProperties")
		props, ok := v["properties"].(obj)
		required, valid := v["required"].([]any)
		if !ok || !valid || v["additionalProperties"] != false || len(required) != len(props) {
			return fail()
		}
		checked := map[string]bool{}
		for _, key := range required {
			name, ok := key.(string)
			if !ok || checked[name] {
				return fail()
			}
			checked[name] = true
			child, _ := props[name].(obj)
			if d := portable(child, path+"/properties/"+escape(name)); d != nil {
				return d
			}
		}
	default:
		return fail()
	}
	for k := range v {
		if !slices.Contains(keys, k) {
			return fail()
		}
	}
	return nil
}

func assignable(source, target obj) bool {
	if portable(source, "") != nil || portable(target, "") != nil || source["type"] != target["type"] {
		return false
	}
	switch source["type"] {
	case "array":
		return assignable(source["items"].(obj), target["items"].(obj))
	case "integer":
		return source["minimum"].(float64) >= target["minimum"].(float64) && source["maximum"].(float64) <= target["maximum"].(float64)
	case "string":
		return target["pattern"] == nil || source["pattern"] == target["pattern"]
	default:
		return hash(source) == hash(target)
	}
}
