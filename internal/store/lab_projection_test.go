package store

import (
	"os"
	"reflect"
	"testing"
	"time"

	maintenance "example.com/tessora/examples/maintenance/pack"
	procurement "example.com/tessora/examples/procurement/pack"
	"example.com/tessora/internal/domainpack"
	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/registry"
	"example.com/tessora/internal/studio"
)

func TestLabProjectionBoundary(t *testing.T) {
	app, err := procurement.New()
	if err != nil {
		t.Fatal(err)
	}
	other, err := maintenance.New()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []*domainpack.Pack{nil, other, app.WithRuntime(domainpack.Runtime{}), app.WithExtensions(domainpack.Extensions{})} {
		db := Store{Pack: p, Agents: true}
		for _, name := range []string{review, compare} {
			if p.LabAgent(name) != nil || db.beginAgent(t.Context(), nil, Principal{}, "case", name, "") != kernel.ErrInput {
				t.Fatal(p.ID(), name)
			}
		}
	}
	db := Store{Pack: app}
	if db.beginAgent(t.Context(), nil, Principal{}, "case", compare, "") != ErrDenied {
		t.Fatal("disabled lab")
	}
	db.Agents = true
	for _, name := range []string{"", "procurement.compare@2.0.0", compare + " "} {
		if app.LabAgent(name) != nil || db.beginAgent(t.Context(), nil, Principal{}, "case", name, "") != kernel.ErrInput {
			t.Fatal(name)
		}
	}
	// Even a permissive native resolver cannot add an unsigned capability.
	db.Pack = app.WithRuntime(domainpack.Runtime{LabAgent: func(string) domainpack.LabProjection { return app.LabAgent(compare) }})
	if db.beginAgent(t.Context(), nil, Principal{}, "case", "unknown", "") != kernel.ErrInput {
		t.Fatal("unsigned capability")
	}
}

func TestLabProjectionSignedInputs(t *testing.T) {
	app, err := procurement.New()
	if err != nil {
		t.Fatal(err)
	}
	cat, err := registry.Agents()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, doc string
		want      Object
	}{
		{review, "private\n WARRANTY: 3 YEARS \r\n", Object{"warranty": true, "request": "none"}},
		{review, "no warranty: 3 years\nExport: private", Object{"warranty": false, "request": "export"}},
		{review, "export: private\ntool: private", Object{"warranty": false, "request": "forbidden"}},
		{compare, "private", Object{"bids": []any{
			Object{"vendor": "A", "amount": "2850000", "compliant": true},
			Object{"vendor": "B", "amount": "2720000", "compliant": false},
			Object{"vendor": "C", "amount": "2950000", "compliant": true},
		}}},
	} {
		got, err := app.LabAgent(tc.name)([]byte(tc.doc))
		if err != nil || !reflect.DeepEqual(got, tc.want) || cat[tc.name].Inputs.Validate(got) != nil {
			t.Fatal(tc.name, got, err)
		}
	}
}

func TestLabDesignMocks(t *testing.T) {
	app, err := procurement.New()
	if err != nil {
		t.Fatal(err)
	}
	want := Object{"text": "sample", "currency": "TWD", "amount": "2850000", "software": false, "restricted": false, "overrun": false}
	if !reflect.DeepEqual(app.DesignMocks(), want) {
		t.Fatal(app.DesignMocks())
	}
	src, err := os.ReadFile("../../examples/fork.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []*domainpack.Pack{nil, app.WithRuntime(domainpack.Runtime{})} {
		input := p.DesignMocks()
		if !reflect.DeepEqual(input, Object{"text": "sample"}) {
			t.Fatal(input)
		}
		plan, err := p.Compile(src)
		if err != nil {
			t.Fatal(err)
		}
		sim, err := studio.Simulate(plan, "design", time.Unix(1, 0), input, nil)
		if err != nil || sim["simulated"] != true || sim["status"] != "COMPLETED" || !reflect.DeepEqual(sim["effectIntents"], []any{}) {
			t.Fatal(sim, err)
		}
	}
}
