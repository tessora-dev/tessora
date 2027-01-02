package registry

import (
	"errors"
	"example.com/tessora/sdk/go/pack"
	"maps"
	"slices"
)

// Extend makes a host-private catalog. Development remains immutable.
func Extend(tasks []pack.Task) (*Catalog, error) {
	base, err := Development()
	if err != nil {
		return nil, err
	}
	c := &Catalog{Workflow: base.Workflow, Providers: maps.Clone(base.Providers), Tasks: map[string]pack.Task{}}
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
		t.Inputs = maps.Clone(t.Inputs)
		t.Outputs = maps.Clone(t.Outputs)
		c.Tasks[t.Uses] = t
		c.Providers[t.Uses] = Capability{t.Digest(), in, out}
	}
	return c, nil
}

func portDocument(ports pack.Ports) any {
	props := map[string]any{}
	required := []any{}
	// Sorted: the compiler reports missing inputs in the order of required.
	for _, key := range slices.Sorted(maps.Keys(ports)) {
		typ := ports[key]
		shape, _ := pack.ParsePort(typ)
		props[key] = shape.Schema()
		required = append(required, key)
	}
	return map[string]any{"type": "object", "properties": props, "required": required, "additionalProperties": false}
}
