// Shape describes the bounded, closed ports of dataflow workflows.
package pack

import (
	"encoding/json"
	"math"
	"reflect"
	"regexp"
	"strings"
	"unicode/utf8"
)

type Shape struct {
	Type       string           `json:"type"`
	Properties map[string]Shape `json:"properties,omitempty"`
	Items      *Shape           `json:"items,omitempty"`
	MaxItems   int              `json:"maxItems,omitempty"`
	MinLength  int              `json:"minLength,omitempty"`
	Nullable   bool             `json:"nullable,omitempty"`
	Default    json.RawMessage  `json:"default,omitempty"`
}

// Port encodes a complex required port without changing legacy task digests.
func Port(s Shape) (string, error) {
	if !s.valid(0, false) {
		return "", invalid
	}
	b, e := json.Marshal(s)
	if e != nil || len(b) > 8192 {
		return "", invalid
	}
	return "schema:" + string(b), nil
}

func ParsePort(v string) (Shape, bool) {
	switch v {
	case "string":
		return Shape{Type: v, MinLength: 1}, true
	case "boolean", "number", "integer", "artifact":
		return Shape{Type: v}, true
	}
	raw, ok := strings.CutPrefix(v, "schema:")
	var s Shape
	if !ok || len(raw) > 8192 || json.Unmarshal([]byte(raw), &s) != nil {
		return Shape{}, false
	}
	canonical, e := Port(s)
	return s, e == nil && canonical == v
}

// Inputs is the workflow's data declaration. Reject misspelled keywords,
// ambiguous aliases and reference defaults. Defaults apply at admission only.
func Inputs(v any) (Shape, bool) {
	b, e := json.Marshal(v)
	var fields map[string]Shape
	if e != nil || len(b) > 32768 || json.Unmarshal(b, &fields) != nil {
		return Shape{}, false
	}
	raw, _ := json.Marshal(fields)
	var round any
	if json.Unmarshal(raw, &round) != nil || !reflect.DeepEqual(v, round) {
		return Shape{}, false
	}
	root := Shape{Type: "object", Properties: fields}
	refs := 0
	for _, s := range fields {
		if s.Type == "artifact" {
			refs++
		}
	}
	return root, refs <= 8 && root.valid(0, true)
}
func (s Shape) valid(depth int, input bool) bool {
	if depth > 8 || s.Type != "object" && s.Properties != nil || s.Type != "array" && (s.Items != nil || s.MaxItems != 0) || s.Type != "string" && s.MinLength != 0 {
		return false
	}
	switch s.Type {
	case "string":
		if s.MinLength < 0 || s.MinLength > 65536 {
			return false
		}
	case "integer", "number", "boolean":
	case "artifact":
		return (input && depth == 1 || !input && depth == 0) && !s.Nullable && s.Default == nil
	case "object":
		if len(s.Properties) == 0 || len(s.Properties) > 64 {
			return false
		}
		for key, f := range s.Properties {
			if !fieldName.MatchString(key) || !f.valid(depth+1, input) {
				return false
			}
		}
	case "array":
		if s.Items == nil || s.MaxItems < 1 || s.MaxItems > 1024 || s.Items.Default != nil || !s.Items.valid(depth+1, input) {
			return false
		}
	default:
		return false
	}
	if s.Default != nil {
		var d any
		if !input || s.Type == "array" || s.Type == "object" || json.Unmarshal(s.Default, &d) != nil {
			return false
		}
		_, ok := s.Normalize(d)
		return ok
	}
	return true
}

// Normalize never mutates the submitted data or coerces an explicit null.
func (s Shape) Normalize(v any) (any, bool) {
	budget := 64 << 10
	return s.normalize(v, &budget)
}
func (s Shape) normalize(v any, budget *int) (any, bool) {
	if v == nil {
		return nil, s.Nullable
	}
	switch s.Type {
	case "string":
		t, ok := v.(string)
		return v, ok && utf8.ValidString(t) && utf8.RuneCountInString(t) >= s.MinLength
	case "boolean":
		_, ok := v.(bool)
		return v, ok
	case "number", "integer":
		x, ok := v.(float64)
		return v, ok && math.Abs(x) < 1<<53 && (s.Type == "number" || math.Trunc(x) == x)
	case "object":
		m, ok := v.(map[string]any)
		if !ok || m == nil {
			return nil, false
		}
		for k := range m {
			if _, ok := s.Properties[k]; !ok {
				return nil, false
			}
		}
		out := map[string]any{}
		for k, field := range s.Properties {
			val, present := m[k]
			if !present {
				*budget -= len(k) + len(field.Default) + 3
				if *budget < 0 || field.Default == nil || json.Unmarshal(field.Default, &val) != nil {
					return nil, false
				}
			}
			normalized, valid := field.normalize(val, budget)
			if !valid {
				return nil, false
			}

			out[k] = normalized
		}
		return out, true
	case "array":
		values, ok := v.([]any)
		if !ok || s.Items == nil || values == nil || len(values) > s.MaxItems {
			return nil, false
		}
		out := make([]any, len(values))
		for i, item := range values {
			var valid bool
			out[i], valid = s.Items.normalize(item, budget)
			if !valid {
				return nil, false
			}
		}
		return out, true
	case "artifact":
		m, ok := v.(map[string]any)
		if !ok || len(m) != 4 {
			return nil, false
		}
		id, _ := m["id"].(string)
		digest, _ := m["sha256"].(string)
		size, _ := m["size"].(float64)
		media, _ := m["media"].(string)
		return v, objectID.MatchString(id) && objectSHA.MatchString(digest) && size >= 1 && size <= 1<<20 && math.Trunc(size) == size && Media(media)
	}
	return nil, false
}

func Media(m string) bool {
	return m == "application/json" || m == "application/octet-stream" || m == "text/plain"
}

var fieldName = regexp.MustCompile("^[a-zA-Z_][a-zA-Z0-9_]{0,62}$")
var objectID = regexp.MustCompile("^[A-Za-z0-9_-]{16,128}$")
var objectSHA = regexp.MustCompile("^[a-f0-9]{64}$")

// Schema renders the same constraints for the offline dispatch validator.
func (s Shape) Schema() map[string]any {
	m := map[string]any{"type": s.Type}
	if s.Nullable {
		m["type"] = []any{s.Type, "null"}
	}
	switch s.Type {
	case "artifact":
		return map[string]any{"type": "object", "additionalProperties": false, "required": []any{"id", "sha256", "size", "media"}, "properties": map[string]any{
			"id": map[string]any{"type": "string", "pattern": objectID.String()}, "sha256": map[string]any{"type": "string", "pattern": objectSHA.String()},
			"size": map[string]any{"type": "integer", "minimum": float64(1), "maximum": float64(1 << 20)}, "media": map[string]any{"enum": []any{"application/json", "application/octet-stream", "text/plain"}}}}
	case "number", "integer":
		m["exclusiveMinimum"] = -float64(1 << 53)
		m["exclusiveMaximum"] = float64(1 << 53)
	case "string":
		m["minLength"] = float64(s.MinLength)
	case "array":
		m["maxItems"] = float64(s.MaxItems)
		m["items"] = s.Items.Schema()
	case "object":
		props := map[string]any{}
		required := []any{}
		for k, f := range s.Properties {
			props[k] = f.Schema()
			required = append(required, k)
		}
		m["properties"] = props
		m["required"] = required
		m["additionalProperties"] = false
	}
	return m
}
