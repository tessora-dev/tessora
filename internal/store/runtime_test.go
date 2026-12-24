package store

import (
	"testing"

	maintenance "example.com/tessora/examples/maintenance/pack"
	procurement "example.com/tessora/examples/procurement/pack"
	"example.com/tessora/internal/domainpack"
	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/registry"
)

func TestRuntimeRejectsUnboundEvidence(t *testing.T) {
	other, err := maintenance.New()
	if err != nil {
		t.Fatal(err)
	}
	app, err := procurement.New()
	if err != nil {
		t.Fatal(err)
	}
	p := Principal{Tenant: "acme", Namespace: "lab", Actor: "shipment", Role: "signal"}
	f := Signal{EventID: "evt", CaseID: "case", Revision: 1, Correlation: "poId", Reference: "order"}
	f.Payload.Receipt = "receipt"
	a := Assignment{Run: "run", Visit: "visit", CaseID: "case", Unit: "sales", Kind: "buyer", Amount: "1", Currency: "TWD"}
	// Retain the same source, extension flags, roles and declaration but
	// remove the actual runtime. Rejection must precede ID allocation or SQL.
	for _, pack := range []*domainpack.Pack{nil, other, app.WithRuntime(domainpack.Runtime{})} {
		db := Store{Pack: pack}
		for _, kind := range []string{"manager", "buyer"} {
			a.Kind = kind
			if _, err := db.OpenHuman(t.Context(), Principal{Actor: "kernel"}, a); err != kernel.ErrInput {
				t.Fatalf("%s %s: %v", pack.ID(), kind, err)
			}
		}
		if _, err := db.Signal(t.Context(), p, f); err != ErrDenied {
			t.Fatalf("%s: %v", pack.ID(), err)
		}
		if pack.AssignmentKind("procurementGroup") != "" || pack.CompareOnApproval("buyer") {
			t.Fatal(pack.ID())
		}
	}
	db := Store{Pack: app}
	for _, bad := range []Principal{{Actor: "shipment", Role: "buyer"}, {Actor: "other", Role: "signal"}, {Actor: "shipment", Role: "signal", Pool: "echo"}} {
		bad.Tenant, bad.Namespace = p.Tenant, p.Namespace
		if _, err := db.Signal(t.Context(), bad, f); err != ErrDenied {
			t.Fatal(bad, err)
		}
	}
	f.Correlation = "assetId"
	if _, err := db.Signal(t.Context(), p, f); err != kernel.ErrInput {
		t.Fatal(err)
	}
}

func TestRuntimeLegacyBindings(t *testing.T) {
	app, err := procurement.New()
	if err != nil {
		t.Fatal(err)
	}
	if app.AssignmentKind("managerOfRequester") != "manager" || app.AssignmentKind("procurementGroup") != "buyer" || app.AssignmentKind("unknown") != "" || !app.CompareOnApproval("buyer") || app.CompareOnApproval("manager") {
		t.Fatal("assignment mapping")
	}
	for _, kind := range []string{"manager", "buyer"} {
		if !app.ValidAssignment(kind, "9223372036854775807", "TWD") || !app.ValidAssignment(kind, "0", "TWD") || app.ValidAssignment(kind, "0", "USD") {
			t.Fatal(kind)
		}
		for _, amount := range []string{"", "01", "-1", "+1", "9223372036854775808"} {
			if app.ValidAssignment(kind, amount, "TWD") {
				t.Fatal(kind, amount)
			}
		}
	}
	source, field, ok := app.SignalBinding()
	if !ok {
		t.Fatal("missing signal binding")
	}
	p := Principal{Tenant: "acme", Namespace: "lab"}
	got, err := correlationKey(p, source, field, "case", 3, "order")
	want, e := registry.Digest([]any{"acme", "lab", "shipment", "case", int64(3), "poId", "order"})
	if err != nil || e != nil || got != want {
		t.Fatal(got, want, err, e)
	}
}

type inspectionPolicy struct{}

func (inspectionPolicy) AssignmentKind(name string) string {
	if name == "onCall" {
		return "inspection"
	}
	return ""
}
func (inspectionPolicy) ValidAssignment(kind, amount, currency string) bool {
	return kind == "inspection" && amount == "7" && currency == "EUR"
}

func TestRuntimeAlternativeBindings(t *testing.T) {
	base, err := domainpack.New(domainpack.Declaration{ID: "plant", Version: "1", Title: "Plant", Suggestions: []domainpack.Suggestion{{Label: "Inspect"}}}, [][]string{{"inspection", "inspection", "read"}}, func(string) (map[string]any, bool) { return nil, false }, nil, "sensor")
	if err != nil {
		t.Fatal(err)
	}
	app := base.WithRuntime(domainpack.Runtime{Human: inspectionPolicy{}, Correlation: "assetId"})
	if !app.ValidAssignment(app.AssignmentKind("onCall"), "7", "EUR") || app.ValidAssignment("buyer", "7", "TWD") || base.ValidAssignment("inspection", "7", "EUR") {
		t.Fatal("policy isolation")
	}
	if source, field, ok := app.SignalBinding(); !ok || source != "sensor" || field != "assetId" {
		t.Fatal(source, field, ok)
	}
	if _, _, ok := base.SignalBinding(); ok {
		t.Fatal("mutated base")
	}
}
