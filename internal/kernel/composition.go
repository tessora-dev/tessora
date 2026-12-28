package kernel

import (
	"encoding/json"
	"strings"

	"example.com/tessora/internal/graph"
)

// Materialize the entire child input vector once, before the first window.
// Further windows and operator restarts only read the persisted visit.
func (s State) projectChildren(n graph.Node, scope Branch) (Object, string) {
	resolve := func(raw any) (any, bool) {
		path, ok := raw.(string)
		if !ok || !strings.HasPrefix(path, "$") {
			return raw, true
		}
		if strings.HasPrefix(path, "$$") {
			return path[1:], true
		}
		return s.controlLookup(scope, path)
	}
	if n.Kind == "call" {
		if fields, ok := n.Bind["input"].(Object); ok {
			row := Object{}
			for k, raw := range fields {
				x, ok := resolve(raw)
				if !ok {
					return nil, "MISSING_EVIDENCE"
				}
				row[k] = x
			}
			return Object{"input": row}, ""
		}
		x, ok := resolve(n.Bind["input"])
		if !ok {
			return nil, "MISSING_EVIDENCE"
		}
		return Object{"input": x}, ""
	}
	raw, ok := resolve(n.Bind["items"])
	items, array := raw.([]any)
	if !ok || !array {
		return nil, "MISSING_EVIDENCE"
	}
	if len(items) > n.Limit {
		return nil, "MAP_LIMIT"
	}
	if n.Project == nil {
		return Object{"items": items}, ""
	}
	projected := make([]any, len(items))
	size := 0
	for i, item := range items {
		row := Object{}
		for key, path := range n.Project {
			parts := strings.Split(path, ".")
			switch parts[0] {
			case "$index":
				row[key] = float64(i)
			case "$item":
				val := item
				for _, part := range parts[1:] {
					obj, _ := val.(Object)
					val, ok = obj[part]
					if !ok {
						return nil, "MISSING_EVIDENCE"
					}
				}
				row[key] = val
			default:
				x, ok := resolve(path)
				if !ok {
					return nil, "MISSING_EVIDENCE"
				}
				row[key] = x
			}
		}
		b, e := json.Marshal(row)
		size += len(b)
		if e != nil || size > 64<<10 {
			return nil, "LIMIT_EXCEEDED"
		}
		projected[i] = row
	}
	return Object{"items": projected}, ""
}
