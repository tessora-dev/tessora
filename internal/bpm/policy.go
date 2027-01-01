package bpm

import "example.com/tessora/internal/store"

// Review is the incident policy of this module. Two people and a signed
// statement close an incident, so one operator cannot. The other two actions
// and who recovers a run stay as the core's policy has them.
type Review struct {
	// Core says who recovers a run. The core's own policy when nil.
	Core store.IncidentPolicy
	// Reconciler is the role that settles the review of an external write,
	// effect-reconciler when empty.
	Reconciler string
}

func (r Review) core() store.IncidentPolicy {
	if r.Core == nil {
		return store.Operators{}
	}
	return r.Core
}

func (r Review) Operator(role string) bool { return r.core().Operator(role) }

func (r Review) Own() bool { return r.core().Own() }

func (r Review) Alone(action string) bool {
	return action != store.IncidentClose && r.core().Alone(action)
}

func (r Review) reconciler(role string) bool {
	if r.Reconciler == "" {
		return role == "effect-reconciler"
	}
	return role == r.Reconciler
}

// rules is the policy this module works under. A store whose policy was
// replaced after Install keeps that policy for who recovers a run.
func rules(db store.Store) Review {
	if r, ok := db.Incidents.(Review); ok {
		return r
	}
	return Review{Core: db.Incidents}
}
