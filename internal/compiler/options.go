package compiler

import "strings"

// These constants belong to the canonical graph, never to user input. The
// parsed node is a detached copy, so deleting them here preserves the digest.
func (p *Plan) options(n *Node, profile Profile) error {
	if n.Kind == "map" {
		n.Limit = MapLimit
		n.Window = MapLimit
	}
	if !releaseRef.MatchString(n.Uses) {
		return nil
	}
	switch n.Kind {
	case "map":
		_, l := n.Bind["limit"]
		_, w := n.Bind["window"]
		if !l && !w {
			return nil
		}
		for _, key := range []string{"limit", "window"} {
			v, ok := n.Bind[key].(float64)
			maxVal := 256
			if key == "window" {
				maxVal = min(n.Limit, MapLimit)
			}
			if !ok || v < 1 || v > float64(maxVal) || float64(int(v)) != v {
				return n.invalid("/bind/"+key, "require integral limit (1..256) and window (1..min(limit,16))")
			}
			if key == "limit" {
				n.Limit = int(v)
			} else {
				n.Window = int(v)
			}
			delete(n.Bind, key)
		}
	case "call":
		if value, ok := n.Bind["compensate"]; ok {
			undo, _ := value.(string)
			_, decision := profile.Decisions[undo]
			_, agent := profile.Agents[undo]
			if !releaseRef.MatchString(undo) || undo == n.Uses || decision || agent {
				return n.invalid("/bind/compensate", "expected a distinct pinned workflow")
			}
			n.Compensate = undo
			p.lock[undo] = strings.TrimPrefix(undo, "release:")
			delete(n.Bind, "compensate")
		}
	}
	return nil
}
