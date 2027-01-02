//go:build !core

package main

import (
	"testing"

	"example.com/tessora/internal/store"
)

// The default build is the core with the process management module: the
// handler of a human node, the operations of a task and of the two
// reviews, and an incident policy under which closing takes two people.
func TestComposedWithProcessManagement(t *testing.T) {
	db := compose(store.Store{})
	if composition != "bpm" || db.Waits["human"] == nil || db.Cases == nil {
		t.Fatal("the process management module is not installed", composition)
	}
	for _, name := range []string{"reviewIncidents", "reviewEffects", "decide", "claimHumanTask"} {
		if db.Operations[name] == nil {
			t.Fatal("missing operation", name)
		}
	}
	if db.IncidentRules().Alone(store.IncidentClose) {
		t.Fatal("one operator may close where the review by two people is installed")
	}
}
