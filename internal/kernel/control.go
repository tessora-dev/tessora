package kernel

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"example.com/tessora/internal/canonical"
	"example.com/tessora/internal/control"
	"example.com/tessora/internal/graph"
)

// ControlState is part of the committed snapshot. Frames are keyed by the
// fork visit (not the fork definition) and its branch label.
type ControlState struct {
	Execution string
	Present   map[string]bool
	Frames    map[string]Frame
}
type Frame struct {
	Vars  Object
	Stack []Iteration
}
type Iteration struct {
	Header, Entry string
	Index         int
	Items         []any
}

func frameKey(b Branch) string { return b.ForkVisit + ":" + b.Label }
func (f Frame) clone() Frame {
	f.Vars = maps.Clone(f.Vars)
	f.Stack = slices.Clone(f.Stack)
	return f
}
func (c *ControlState) clone() *ControlState {
	if c == nil {
		return nil
	}
	out := *c
	out.Frames = maps.Clone(c.Frames)
	return &out
}
func (s State) controlLookup(scope Branch, path string) (any, bool) {
	parts := strings.Split(path, ".")
	rest := parts[1:]
	var v any
	frame, ok := s.Control.Frames[frameKey(scope)]
	if !ok {
		return nil, false
	}
	switch parts[0] {
	case "$input":
		v = s.Input
	case "$nodes":
		if len(parts) < 3 {
			return nil, false
		}
		v, ok = s.Outputs[parts[1]]
		if !ok {
			return nil, false
		}
		rest = parts[3:]
	case "$vars":
		v = frame.Vars
	case "$execution":
		v = Object{"id": s.Control.Execution, "release": s.Digest}
	case "$item", "$index":
		if len(frame.Stack) == 0 {
			return nil, false
		}
		current := frame.Stack[len(frame.Stack)-1]
		if parts[0] == "$index" {
			return float64(current.Index), true
		}
		if current.Index < 0 || current.Index >= len(current.Items) {
			return nil, false
		}
		v = current.Items[current.Index]
	default:
		return nil, false
	}
	for _, key := range rest {
		m, ok := v.(Object)
		if !ok {
			return nil, false
		}
		v, ok = m[key]
		if !ok {
			return nil, false
		}
	}
	return v, true
}

// Persist only the chosen edge, iteration identity and digest in history.
// Neither collection contents nor variable values appear in these events.
func (r Reducer) recordControl(s *State, v Visit, edge string) bool {
	raw, e := json.Marshal(s.Control)
	if e != nil || len(raw) > 256<<10 {
		r.incident(s, "", "LIMIT_EXCEEDED")
		return false
	}
	digest, e := canonical.Digest(s.Control)
	if e != nil {
		r.incident(s, "", "MISSING_EVIDENCE")
		return false
	}
	data := Object{"digest": digest, "node": v.Node, "visit": v.ID, "edge": edge}
	f := s.Control.Frames[frameKey(v.Scope)]
	if len(f.Stack) != 0 {
		top := f.Stack[len(f.Stack)-1]
		data["loop"] = top.Entry
		data["index"] = float64(top.Index)
	}
	r.emit(s, "CONTROL_STEP", data)
	return true
}

func (s State) choose(n graph.Node, v Visit) (string, string) {
	key := frameKey(v.Scope)
	f, ok := s.Control.Frames[key]
	if !ok {
		return "", "MISSING_EVIDENCE"
	}
	frameBefore := f
	f = f.clone()
	eval := func(expr any) (any, bool) {
		return control.Eval(expr, func(path string) (any, bool) { return s.controlLookup(v.Scope, path) }, s.Control.Present)
	}
	edge := "ok"
	switch n.Kind {
	case "if":
		x, ok := eval(n.Bind["when"])
		yes, valid := x.(bool)
		if !ok || !valid {
			return "", "INVALID_EXPRESSION"
		}
		edge = "else"
		if yes {
			edge = "then"
		}
	case "switch":
		x, ok := eval(n.Bind["value"])
		if _, valid := control.Scalar(x); !ok || !valid {
			return "", "INVALID_EXPRESSION"
		}
		edge = "default"
		for label, value := range n.Bind["cases"].(Object) {
			if x == value {
				edge = label
				break
			}
		}
	case "set":
		// Read every right hand side from the same pre-assignment frame.
		for _, name := range slices.Sorted(maps.Keys(n.Bind)) {
			value, valid := eval(n.Bind[name])
			if !valid {
				return "", "INVALID_EXPRESSION"
			}
			f.Vars[name] = value
		}
	case "break", "continue":
		if len(f.Stack) == 0 {
			return "", "MISSING_EVIDENCE"
		}
		if n.Kind == "break" {
			f.Stack = f.Stack[:len(f.Stack)-1]
		}
	case "while", "doWhile", "forEach":
		fresh := len(f.Stack) == 0 || f.Stack[len(f.Stack)-1].Header != n.ID
		if fresh {
			step := Iteration{Header: n.ID, Entry: v.ID}
			if n.Kind == "forEach" {
				x, valid := eval(n.Bind["items"])
				items, ok := x.([]any)
				if !ok || !valid {
					return "", "MISSING_EVIDENCE"
				}
				if len(items) > n.Limit {
					return "", "LOOP_LIMIT"
				}
				step.Items = items
			}
			f.Stack = append(f.Stack, step)
		} else {
			f.Stack[len(f.Stack)-1].Index++
		}
		current := f.Stack[len(f.Stack)-1]
		enter := true
		if n.Kind == "forEach" {
			enter = current.Index < len(current.Items)
		} else if n.Kind != "doWhile" || !fresh {
			// Conditions see the enclosing context, never the previous inner item.
			if !fresh {
				outer := f
				outer.Stack = f.Stack[:len(f.Stack)-1]
				s.Control.Frames[key] = outer
			}
			x, valid := eval(n.Bind["when"])
			s.Control.Frames[key] = frameBefore
			enter, ok = x.(bool)
			if !valid || !ok {
				return "", "INVALID_EXPRESSION"
			}
		}
		if enter {
			if current.Index >= n.Limit {
				return "", "LOOP_LIMIT"
			}
			edge = "body"
		} else {
			edge = "done"
			f.Stack = f.Stack[:len(f.Stack)-1]
		}
	}
	s.Control.Frames[key] = f
	return edge, ""
}

func (s State) openFrames(fork Visit) bool {
	parent, ok := s.Control.Frames[frameKey(fork.Scope)]
	if !ok {
		return false
	}
	for _, label := range fork.Expected {
		s.Control.Frames[frameKey(Branch{fork.ID, label})] = parent
	}
	return true
}

func (s State) mergeFrames(fork Visit, n graph.Node) bool {
	parent, ok := s.Control.Frames[frameKey(fork.Scope)]
	if !ok {
		return false
	}
	parent = parent.clone()
	for name, raw := range n.Bind {
		label, _ := raw.(string)
		v, ok := s.Control.Frames[frameKey(Branch{fork.ID, label})].Vars[name]
		if !ok {
			return false
		}
		parent.Vars[name] = v
	}
	// Drop descendants too when a partial barrier cancels an inner fork.
	for id, v := range s.Visits {
		if id != fork.ID && v.State != "CANCELLED" {
			continue
		}
		for _, label := range v.Expected {
			delete(s.Control.Frames, frameKey(Branch{id, label}))
		}
	}
	s.Control.Frames[frameKey(fork.Scope)] = parent
	return true
}
