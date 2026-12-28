// Package control implements the finite, data-only expression language of
// control v1. The same operator signatures drive validation and evaluation.
package control

import (
	"math"
	"strings"
	"unicode/utf8"

	"example.com/tessora/sdk/go/pack"
)

type Shape = pack.Shape
type Object = map[string]any
type Resolver func(path string) (Shape, bool)

func IsLoop(kind string) bool { return kind == "while" || kind == "doWhile" || kind == "forEach" }
func IsStep(kind string) bool {
	switch kind {
	case "if", "switch", "set", "break", "continue":
		return true
	}
	return IsLoop(kind)
}
func Scalar(v any) (Shape, bool) {
	switch x := v.(type) {
	case string:
		return Shape{Type: "string", MinLength: min(1, len(x))}, true
	case float64:
		if math.Abs(x) >= 1<<53 {
			return Shape{}, false
		}
		if math.Trunc(x) == x {
			return Shape{Type: "integer"}, true
		}
		return Shape{Type: "number"}, true
	case bool:
		return Shape{Type: "boolean"}, true
	}
	return Shape{}, false
}
func numeric(t string) bool { return t == "number" || t == "integer" }
func Comparable(a, b Shape) bool {
	return !a.Nullable && !b.Nullable && (numeric(a.Type) && numeric(b.Type) || a.Type == b.Type && (a.Type == "boolean" || a.Type == "string"))
}
func operation(v any) (string, []any, bool) {
	m, ok := v.(Object)
	if !ok || len(m) != 1 {
		return "", nil, false
	}
	for op, raw := range m {
		a, ok := raw.([]any)
		if !ok {
			return "", nil, false
		}
		switch op {
		case "not", "isNull", "present", "size":
			return op, a, len(a) == 1
		case "and", "or":
			return op, a, len(a) >= 2 && len(a) <= 16
		case "eq", "ne", "lt", "le", "gt", "ge", "add", "sub", "in", "contains":
			return op, a, len(a) == 2
		}
	}
	return "", nil, false
}
func Infer(v any, lookup Resolver) (Shape, bool) {
	budget := 128
	var infer func(any, int) (Shape, bool)
	infer = func(v any, depth int) (Shape, bool) {
		budget--
		if depth > 12 || budget < 0 {
			return Shape{}, false
		}
		if s, ok := v.(string); ok && strings.HasPrefix(s, "$") && !strings.HasPrefix(s, "$$") {
			return lookup(s)
		}
		if t, ok := Scalar(v); ok {
			return t, true
		}
		op, args, ok := operation(v)
		if !ok {
			return Shape{}, false
		}
		ts := make([]Shape, len(args))
		for i, a := range args {
			t, ok := infer(a, depth+1)
			if !ok || t.Type == "artifact" || t.Nullable && op != "isNull" && op != "present" {
				return Shape{}, false
			}
			ts[i] = t
		}
		a := ts[0]
		boolean := Shape{Type: "boolean"}
		switch op {
		case "present":
			path, _ := args[0].(string)
			return boolean, strings.HasPrefix(path, "$input.") && strings.Count(path, ".") == 1
		case "isNull":
			return boolean, true
		case "and", "or", "not":
			for _, t := range ts {
				if t.Type != "boolean" {
					return Shape{}, false
				}
			}
			return boolean, true
		case "size":
			return Shape{Type: "integer"}, a.Type == "string" || a.Type == "array"
		}
		b := ts[1]
		switch op {
		case "eq", "ne":
			return boolean, Comparable(a, b)
		case "lt", "le", "gt", "ge":
			return boolean, Comparable(a, b) && a.Type != "boolean"
		case "add", "sub":
			if a.Type == "integer" && b.Type == "integer" {
				return Shape{Type: "integer"}, true
			}
			return Shape{Type: "number"}, numeric(a.Type) && numeric(b.Type)
		case "in":
			return boolean, b.Type == "array" && b.Items != nil && Comparable(a, *b.Items)
		case "contains":
			return boolean, a.Type == "string" && b.Type == "string"
		}
		return Shape{}, false
	}
	return infer(v, 0)
}

// Eval runs only expressions accepted by Infer. Invalid runtime evidence
// returns false rather than promoting a missing value to a condition.
func Eval(v any, lookup func(string) (any, bool), present map[string]bool) (any, bool) {
	if s, ok := v.(string); ok && strings.HasPrefix(s, "$") {
		if strings.HasPrefix(s, "$$") {
			return s[1:], true
		}
		return lookup(s)
	}
	if _, ok := Scalar(v); ok {
		return v, true
	}
	op, args, ok := operation(v)
	if !ok {
		return nil, false
	}
	if op == "present" {
		s, _ := args[0].(string)
		return present[strings.TrimPrefix(s, "$input.")], true
	}
	if op == "and" || op == "or" {
		for _, a := range args {
			x, ok := Eval(a, lookup, present)
			b, valid := x.(bool)
			if !ok || !valid {
				return nil, false
			}
			if b == (op == "or") {
				return b, true
			}
		}
		return op == "and", true
	}
	x, ok := Eval(args[0], lookup, present)
	if !ok {
		return nil, false
	}
	switch op {
	case "not":
		b, ok := x.(bool)
		return !b, ok
	case "isNull":
		return x == nil, true
	case "size":
		switch value := x.(type) {
		case string:
			return float64(utf8.RuneCountInString(value)), true
		case []any:
			return float64(len(value)), true
		}
		return nil, false
	}
	y, ok := Eval(args[1], lookup, present)
	if !ok {
		return nil, false
	}
	if op == "in" {
		list, ok := y.([]any)
		if !ok {
			return nil, false
		}
		for _, e := range list {
			if _, valid := Scalar(e); !valid {
				return nil, false
			}
			if e == x {
				return true, true
			}
		}
		return false, true
	}
	a, ok := Scalar(x)
	b, valid := Scalar(y)
	if !ok || !valid || !Comparable(a, b) {
		return nil, false
	}
	if op == "eq" {
		return x == y, true
	}
	if op == "ne" {
		return x != y, true
	}
	var less bool
	switch left := x.(type) {
	case float64:
		right := y.(float64)
		if op == "add" || op == "sub" {
			if op == "sub" {
				right = -right
			}
			result := left + right
			return result, math.Abs(result) < 1<<53
		}
		less = left < right
	case string:
		right := y.(string)
		if op == "contains" {
			return strings.Contains(left, right), true
		}
		less = left < right
	default:
		return nil, false
	}
	switch op {
	case "lt":
		return less, true
	case "le":
		return less || x == y, true
	case "gt":
		return !less && x != y, true
	case "ge":
		return !less, true
	}
	return nil, false
}
