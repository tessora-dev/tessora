package kernel

import "slices"

// Pending remains the legacy cursor. A mixed run may have several durable
// waits as well as queued tasks. Only the visit identifies a resumption.
func (s State) Waiting(id string) bool {
	return (s.Status == "RUNNING" || s.Status == "WAITING") && s.Visits[id].State == "WAITING"
}

// Settle restores runnable or waiting status after progress or a pause.
func (s *State) Settle() {
	if s.Status != "RUNNING" {
		return
	}
	s.SelectWait()
	if s.Pending != "" {
		for _, t := range s.Tasks {
			if t.State == "QUEUED" {
				return
			}
		}
		s.Status = "WAITING"
	}
}

// SelectWait restores a deterministic compatibility cursor after opening
// subscriptions. Resume always addresses a specific visit.
func (s *State) SelectWait() {
	s.Pending = ""
	for id, v := range s.Visits {
		if v.State == "WAITING" && (s.Pending == "" || id < s.Pending) {
			s.Pending = id
		}
	}

}

// Retire only work below this generation. Ancestor and adjacent forks
// can have the same labels and must stay live.
func (s *State) closeBranches(fork string) {
	for id, v := range s.Visits {
		if v.State != "OPEN" && v.State != "WAITING" && v.State != "QUEUED" {
			continue
		}
		for parent := v.Scope.ForkVisit; parent != ""; parent = s.Visits[parent].Scope.ForkVisit {
			if parent == fork {
				v.State = "CANCELLED"
				s.Visits[id] = v
				break
			}
		}
	}
	for id, t := range s.Tasks {
		if t.State == "QUEUED" && s.Visits[t.Visit].State == "CANCELLED" {
			t.State = "CANCELLED"
			s.Tasks[id] = t
		}
	}
}

func (s State) winners(fork Visit) []any {
	var labels []any
	for _, label := range fork.Expected {
		if slices.Contains(s.Arrivals, Branch{fork.ID, label}) {
			labels = append(labels, label)
		}
	}
	return labels
}
