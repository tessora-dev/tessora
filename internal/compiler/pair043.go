package compiler

import (
	"maps"
	"reflect"
	"slices"
)

// published reports whether n starts a pinned child release.
func published(n Node) bool {
	return (n.Kind == "call" || n.Kind == "map") && releaseRef.MatchString(n.Uses)
}

// UpgradePairs pairs every published call and map of p with the node of the
// same ID in next. The map holds each old child digest and the digest that
// replaces it, including a digest that stays the same. A compensation pin
// is a pair with itself. The caller repeats the check for each pair whose
// two digests differ.
//
// The issues start with UpgradeBaseline. They are followed, by node ID, by:
//
//	added:<id>         next starts a published child that p did not have
//	removed:<id>       p started a published child that next no longer has
//	kind:<id>          the node changed between call, map and any other kind
//	compensation:<id>  the compensation pin changed
//	interface:<id>     the data passed to or returned from the child changed
//	mapping:<id>       the old digest is already paired with another digest
//	merge:<id>         another old digest is already paired with this digest
//
// Edges, limits and every node that starts no published child may change.
// This does not replace UpgradeIssues for a run's executed prefix. Entries
// hold fixed codes and node IDs, never digests, bindings or other plan data.
// The pairs are complete only when no issue is returned.
func (p *Plan) UpgradePairs(next *Plan) (map[string]string, []string) {
	issues := p.UpgradeBaseline(next)
	pairs, sources := map[string]string{}, map[string]string{}
	pair := func(id, old, replacement string) {
		if to, ok := pairs[old]; ok && to != replacement {
			issues = append(issues, "mapping:"+id)
			return
		}
		if from, ok := sources[replacement]; ok && from != old {
			issues = append(issues, "merge:"+id)
			return
		}
		pairs[old], sources[replacement] = replacement, old
	}
	ids := map[string]bool{}
	for _, plan := range []*Plan{p, next} {
		for id, n := range plan.nodes {
			if published(n) {
				ids[id] = true
			}
		}
	}
	for _, id := range slices.Sorted(maps.Keys(ids)) {
		a, b := p.nodes[id], next.nodes[id]
		switch {
		case a.ID == "":
			issues = append(issues, "added:"+id)
			continue
		case b.ID == "":
			issues = append(issues, "removed:"+id)
			continue
		case a.Kind != b.Kind || !published(a) || !published(b):
			issues = append(issues, "kind:"+id)
			continue
		}
		undo, replacement := p.lock[a.Compensate], next.lock[b.Compensate]
		if undo != replacement {
			issues = append(issues, "compensation:"+id)
		}
		if a.InheritCase != b.InheritCase || a.Typed != b.Typed || a.Control != b.Control || !reflect.DeepEqual(a.Bind, b.Bind) ||
			!reflect.DeepEqual(a.Project, b.Project) || !reflect.DeepEqual(p.links[id], next.links[id]) {
			issues = append(issues, "interface:"+id)
		}
		pair(id, p.lock[a.Uses], next.lock[b.Uses])
		if undo != "" && undo == replacement {
			pair(id, undo, undo)
		}
	}
	return pairs, issues
}
