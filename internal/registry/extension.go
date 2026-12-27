package registry

import (
	"errors"
	"example.com/tessora/sdk/go/pack"
	"maps"
)

// Extend makes a host-private catalog. Development remains immutable.
func Extend(tasks []pack.Task) (*Catalog, error) {
	base, err := Development()
	if err != nil {
		return nil, err
	}
	c := &Catalog{base.Workflow, maps.Clone(base.Providers)}
	for _, t := range tasks {
		if _, ok := c.Providers[t.Uses]; ok || !t.Valid() {
			return nil, errors.New("invalid task")
		}
		in, e := compile(portDocument(t.Inputs))
		if e != nil {
			return nil, e
		}
		out, e := compile(portDocument(t.Outputs))
		if e != nil {
			return nil, e
		}
		c.Providers[t.Uses] = Capability{t.Digest(), in, out}
	}
	return c, nil
}

func portDocument(ports pack.Ports) any {
	props := map[string]any{}
	required := []any{}
	for key, typ := range ports {
		field := map[string]any{"type": typ}
		if typ == "string" {
			field["minLength"] = float64(1)
		}
		props[key] = field
		required = append(required, key)
	}
	return map[string]any{"type": "object", "properties": props, "required": required, "additionalProperties": false}
}
