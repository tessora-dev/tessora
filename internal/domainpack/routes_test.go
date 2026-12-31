package domainpack

import (
	"net/http"
	"testing"
)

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

// The host mounts each declared route on a net/http ServeMux, which panics on
// a pattern it cannot parse and on two patterns where neither is the more
// specific one. A set of routes is accepted exactly when that registration
// would succeed, so a wrong declaration is an error and not a crash at start.
func TestRouteDeclarationsRegister(t *testing.T) {
	base := &Pack{studio: Declaration{ID: "inspection", Version: "1.0.0"}}
	paths := []string{
		"cases", "cases/open", "cases/{id}", "cases/{id}/note", "cases/open/{id}", "cases/open/note",
		"cases/{id}/{id}", "cases/{id}/note/{id}", "open/{id}", "open/note", "cases/open/{id}/note", "cases/{id}/open/note",
	}
	registers := func(routes ...Route) (ok bool) {
		defer func() { ok = recover() == nil }()
		mux := http.NewServeMux()
		for _, r := range routes {
			mux.HandleFunc(r.Method+" /v1/namespaces/{namespace}/packs/inspection/"+r.Path, func(http.ResponseWriter, *http.Request) {})
		}
		return true
	}
	accepted, refused := 0, 0
	for _, first := range paths {
		for _, second := range paths {
			for _, method := range []string{"GET", "POST"} {
				routes := []Route{{Method: "GET", Path: first, Operation: "first"}, {Method: method, Path: second, Operation: "second"}}
				if first == second && method == "GET" {
					routes = routes[:1]
				}
				_, err := base.WithRoutes(routes...)
				if want := registers(routes...); (err == nil) != want {
					t.Fatalf("%v: accepted=%v, the host registers=%v", routes, err == nil, want)
				} else if want {
					accepted++
				} else {
					refused++
				}
			}
		}
	}
	if accepted == 0 || refused == 0 {
		t.Fatal(accepted, refused)
	}
	for _, bad := range [][]Route{
		{{Method: "GET", Path: "cases/{id}/note", Operation: "getNote"}, {Method: "GET", Path: "cases/open/{id}", Operation: "getOpen"}},
		{{Method: "POST", Path: "cases/{id}/{id}", Operation: "twice"}},
	} {
		if _, err := base.WithRoutes(bad...); err == nil {
			t.Fatal("accepted", bad)
		}
	}
}
