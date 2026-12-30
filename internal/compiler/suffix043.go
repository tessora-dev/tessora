package compiler

import "maps"

// CoordinatedIssues permits a new child pin only in an unvisited, typed
// suffix. The store supplies the approved transitive replacement map. Keep
// the normal checkpoint verifier authoritative for every other field,
// including the current window, capabilities, compensation and edges.
func (p *Plan) CoordinatedIssues(next *Plan, wait string, visited map[string]int, pairs map[string]string) []string {
	if pairs[p.Digest()] != next.Digest() {
		return p.UpgradeIssues(next, wait, visited)
	}
	view := *next
	view.nodes = maps.Clone(next.nodes)
	view.lock = maps.Clone(next.lock)
	for id, n := range p.nodes {
		m := next.nodes[id]
		if n.Uses == m.Uses || !published(n) || !published(m) || n.Kind != m.Kind || !n.Typed || !m.Typed || !n.Control || !m.Control ||
			n.Compensate != "" || m.Compensate != "" || n.InheritCase || m.InheritCase || visited[id] != 0 || id == wait ||
			pairs[p.lock[n.Uses]] != next.lock[m.Uses] {
			continue
		}
		m.Uses = n.Uses
		view.nodes[id] = m
	}
	// Rebuild only the published child pins from the comparison view. Other
	// capabilities must match exactly. Neither executable plan is modified.
	for use := range view.lock {
		if releaseRef.MatchString(use) {
			delete(view.lock, use)
		}
	}
	for _, n := range view.nodes {
		if published(n) {
			view.lock[n.Uses] = p.lock[n.Uses]
			if view.lock[n.Uses] == "" {
				view.lock[n.Uses] = next.lock[n.Uses]
			}
		}
		if n.Compensate != "" {
			view.lock[n.Compensate] = next.lock[n.Compensate]
		}
	}
	return p.UpgradeIssues(&view, wait, visited)
}
