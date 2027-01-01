package bpm

import (
	"testing"

	maintenance "example.com/tessora/examples/maintenance/pack"
	procurement "example.com/tessora/examples/procurement/pack"
	"example.com/tessora/internal/domainpack"
	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/store"
)

// A Pack without the approval runtime opens no task. Rejection must precede
// ID allocation or SQL. Moved here from TestRuntimeRejectsUnboundEvidence of
// internal/store with the code it covers.
func TestOpenRejectsUnboundAssignment(t *testing.T) {
	other, err := maintenance.New()
	if err != nil {
		t.Fatal(err)
	}
	app, err := procurement.New()
	if err != nil {
		t.Fatal(err)
	}
	a := Assignment{Run: "run", Visit: "visit", CaseID: "case", Unit: "sales", Kind: "buyer", Amount: "1", Currency: "TWD"}
	for _, pack := range []*domainpack.Pack{nil, other, app.WithRuntime(domainpack.Runtime{})} {
		db := Install(store.Store{Pack: pack})
		for _, kind := range []string{"manager", "buyer"} {
			a.Kind = kind
			if _, err := OpenHuman(t.Context(), db, store.Principal{Actor: "kernel"}, a); err != kernel.ErrInput {
				t.Fatalf("%s %s: %v", pack.ID(), kind, err)
			}
		}
	}
}
