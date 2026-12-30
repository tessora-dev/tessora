package domainpack

import (
	"errors"
	"regexp"
	"slices"
)

// Route is one human operation that a trusted Pack asks its host to mount.
// The host places it below /v1/namespaces/{namespace}/packs/{pack id}/,
// authenticates the member and audits the call under Operation. The Pack's
// application code decides everything else, including authorization.
// A data-only bundle carries no code and declares no route.
type Route struct {
	Method    string // GET or POST
	Path      string // for example "cases/{id}/order"
	Operation string
}

var (
	routePath      = regexp.MustCompile(`^[a-z][a-z0-9-]*(/([a-z][a-z0-9-]*|\{id\}))*$`)
	routeOperation = regexp.MustCompile(`^[a-z][A-Za-z0-9]{0,63}$`)
)

func (r Route) valid() bool {
	return (r.Method == "GET" || r.Method == "POST") && len(r.Path) <= 128 && routePath.MatchString(r.Path) && routeOperation.MatchString(r.Operation)
}

// WithRoutes is called only by the composition root that compiles the
// Pack's application in. Neither metadata nor a request can add a route.
func (p *Pack) WithRoutes(routes ...Route) (*Pack, error) {
	if p == nil {
		return nil, errors.New("invalid domain pack")
	}
	seen := map[string]bool{}
	for _, r := range routes {
		if !r.valid() || seen[r.Operation] || seen[r.Method+" "+r.Path] {
			return nil, errors.New("invalid pack route")
		}
		seen[r.Operation], seen[r.Method+" "+r.Path] = true, true
	}
	configured := *p
	configured.routes = slices.Clone(routes)
	return &configured, nil
}

func (p *Pack) Routes() []Route {
	if p == nil {
		return nil
	}
	return slices.Clone(p.routes)
}
