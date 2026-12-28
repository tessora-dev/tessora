package kernel

import (
	"maps"
	"slices"
)

// Segment retains loop budgets even when the old event stream and visits
// stay behind. Counts exclude visits copied into this segment.
type Segment struct {
	Barrier                 *Barrier `json:",omitempty"`
	Previous                string
	Number, Retries, Manual int
	Prior                   map[string]int
}

func (s State) Counts() map[string]int {
	counts := map[string]int{}
	if s.Segment != nil {
		maps.Copy(counts, s.Segment.Prior)
	}
	for _, v := range s.Visits {
		counts[v.Node]++
	}
	return counts
}

// Barrier carries a completed prefix only. The visit and deadline belong
// to the successor. Historical children remain owned by their original run.
type Barrier struct {
	Visit     string
	DueMicros int64
	Results   []Object
}

func (s State) Prefix(visit string) []Object {
	if s.Segment != nil && s.Segment.Barrier != nil && s.Segment.Barrier.Visit == visit {
		return s.Segment.Barrier.Results
	}
	return nil
}

// ContinueAt resumes one root checkpoint. A failed branch may keep an
// all-of barrier only if every sibling has already arrived.
func (r Reducer) ContinueAt(s State, previous, visit string, action string) (State, error) {
	if s.Control != nil && s.Digest != r.Plan.Digest() {
		return State{}, ErrConflict
	}
	retry := action == "retry"
	v, ok := s.Visits[visit]
	if !ok || v.ID != visit || len(s.Undo) != 0 || s.AfterUndo != "" || s.Service != "" || !r.Plan.AcceptsStart(s.Input) {
		return State{}, ErrConflict
	}
	seg := &Segment{Previous: previous, Number: 1, Prior: s.Counts()}
	if s.Segment != nil {
		seg.Number += s.Segment.Number
		seg.Retries = s.Segment.Retries
		seg.Manual = s.Segment.Manual
	}
	if retry {
		seg.Retries++
	}
	if !retry && action != "automatic" {
		seg.Manual++
	}
	if seg.Manual > 64 || seg.Retries > 3 {
		return State{}, ErrConflict
	}
	next := State{Control: s.Control.clone(), Digest: r.Plan.Digest(), Status: "RUNNING", Input: s.Input, Outputs: maps.Clone(s.Outputs), Visits: map[string]Visit{}, Tasks: map[string]Task{}, Segment: seg}
	for id, other := range s.Visits {
		if id == visit {
			continue
		}
		switch other.State {
		case "SUCCEEDED", "RELEASED":
		case "CANCELLED":
			if !retry || id != v.Scope.ForkVisit {
				return State{}, ErrConflict
			}
		default:
			return State{}, ErrConflict
		}
	}
	if v.Scope.ForkVisit != "" {
		f, ok := s.Visits[v.Scope.ForkVisit]
		if !ok || !retry || f.State != "CANCELLED" || f.Scope.ForkVisit != "" || r.Plan.Step(f.Node).Kind != "fork" {
			return State{}, ErrConflict
		}
		labels := s.winners(f)
		if len(labels) != len(f.Expected)-1 {
			return State{}, ErrConflict
		}
		if !slices.Equal(f.Expected, slices.Sorted(maps.Keys(r.Plan.Step(f.Node).Edges))) {
			return State{}, ErrConflict
		}
		missing := false
		for _, label := range f.Expected {
			if label == v.Scope.Label {
				missing = true
			}
		}
		f.ID = r.ID()
		f.State = "OPEN"
		for _, label := range labels {
			if label == v.Scope.Label {
				return State{}, ErrConflict
			}
			next.Arrivals = append(next.Arrivals, Branch{f.ID, label.(string)})
		}
		if !missing {
			return State{}, ErrConflict
		}
		next.Visits[f.ID] = f
		seg.Prior[f.Node]--
		if next.Control != nil {
			for _, label := range f.Expected {
				old := frameKey(Branch{v.Scope.ForkVisit, label})
				frame, ok := next.Control.Frames[old]
				if !ok {
					return State{}, ErrConflict
				}
				delete(next.Control.Frames, old)
				next.Control.Frames[frameKey(Branch{f.ID, label})] = frame
			}
		}
		v.Scope.ForkVisit = f.ID
	}
	v.ID = r.ID()
	seg.Prior[v.Node]--
	n := r.Plan.Step(v.Node)
	if n.Control != (next.Control != nil) {
		return State{}, ErrConflict
	}
	if v.State == "WAITING" && !retry && (n.Kind == "wait" || n.Control && (n.Kind == "call" || n.Kind == "map") && s.Digest == r.Plan.Digest() && (action == "continue" || action == "automatic")) {
		next.Status = "WAITING"
		next.Pending = v.ID
	} else if n.Kind == "task" && ((retry && v.State == "FAILED") || (!retry && v.State == "QUEUED")) && r.Plan.AcceptsInput(n.Uses, v.Input) {
		v.State = "QUEUED"
		next.Tasks[r.ID()] = Task{Node: v.Node, Visit: v.ID, Uses: n.Uses, State: v.State}
	} else {
		return State{}, ErrConflict
	}
	next.Visits[v.ID] = v
	return next, nil
}
