package domainpack

import "testing"

func TestRouteDeclaration(t *testing.T) {
	base := &Pack{studio: Declaration{ID: "inspection", Version: "1.0.0"}}
	ok := Route{Method: "POST", Path: "cases/{id}/note", Operation: "addNote"}
	p, err := base.WithRoutes(ok, Route{Method: "GET", Path: "cases/{id}/note", Operation: "getNote"})
	if err != nil || len(p.Routes()) != 2 || len(base.Routes()) != 0 {
		t.Fatal(err, p.Routes(), base.Routes())
	}
	p.Routes()[0].Operation = "changed"
	if p.Routes()[0] != ok {
		t.Fatal("declaration is mutable")
	}
	for _, bad := range [][]Route{
		{{Method: "DELETE", Path: "cases", Operation: "drop"}},
		{{Method: "GET", Path: "../registry", Operation: "escape"}},
		{{Method: "GET", Path: "/cases", Operation: "absolute"}},
		{{Method: "GET", Path: "cases/{other}", Operation: "wildcard"}},
		{{Method: "GET", Path: "cases/{id...}", Operation: "rest"}},
		{{Method: "GET", Path: "cases", Operation: "Bad Name"}},
		{{Method: "GET", Path: "cases", Operation: ""}},
		{ok, ok},
		{ok, {Method: "POST", Path: "cases/{id}/note", Operation: "second"}},
		{ok, {Method: "GET", Path: "other", Operation: "addNote"}},
	} {
		if _, err := base.WithRoutes(bad...); err == nil {
			t.Fatal("accepted", bad)
		}
	}
	var none *Pack
	if none.Routes() != nil {
		t.Fatal("nil pack declared a route")
	}
	if _, err := none.WithRoutes(ok); err == nil {
		t.Fatal("nil pack accepted a route")
	}
}
