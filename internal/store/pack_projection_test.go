package store

import (
	"testing"

	"example.com/tessora/examples/packs"
	"example.com/tessora/internal/domainpack"
)

func TestPackProjectionBoundary(t *testing.T) {
	app, err := packs.Load("procurement")
	if err != nil {
		t.Fatal(err)
	}
	other, err := packs.Load("maintenance")
	if err != nil {
		t.Fatal(err)
	}
	item := Object{"vendor": "A", "private": "hidden"}
	for _, tc := range []struct {
		p    *domainpack.Pack
		text string
		deny bool
	}{
		{app, "A", false},
		{nil, "", false},
		{other, "", false},
		{other.WithExtensions(domainpack.Extensions{"procurement.purchase": true}), "", false},
		{app.WithRuntime(domainpack.Runtime{}), "", true},
		{app.WithExtensions(domainpack.Extensions{}), "", true},
	} {
		w := transition{Store: Store{Pack: tc.p}}
		if w.childText("map", item) != tc.text || w.childText("call", item) != "" ||
			w.childText("map", Object{"vendor": 42}) != "" || w.childText("map", "plain") != "plain" {
			t.Fatal(tc.p.ID(), "child input")
		}
		i := identity{pack: tc.p, Principal: Principal{Tenant: "acme", Namespace: "lab", Actor: "one", Role: "vendor"}, domain: "acme/lab"}
		invited, err := i.invitationHandle()
		if invited != (tc.p == app) || (tc.deny && err != ErrHidden) || (!tc.deny && err != nil) ||
			(invited && !i.allows("artifact", "download")) {
			t.Fatal(tc.p.ID(), invited, err)
		}
		i.Role = "manager"
		if invited, err := i.invitationHandle(); invited || err != nil {
			t.Fatal(tc.p.ID(), "ordinary download", err)
		}
	}
	i := identity{pack: app, Principal: Principal{Tenant: "acme", Namespace: "lab", Actor: "one", Role: "vendor"}, domain: "other/lab"}
	if invited, err := i.invitationHandle(); invited || err != ErrHidden {
		t.Fatal("foreign membership", invited, err)
	}
}
