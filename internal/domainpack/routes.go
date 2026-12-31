package domainpack

import (
	"errors"
	"regexp"
	"slices"
	"strings"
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
	return (r.Method == "GET" || r.Method == "POST") && len(r.Path) <= 128 && routePath.MatchString(r.Path) &&
		strings.Count(r.Path, "{id}") <= 1 && routeOperation.MatchString(r.Operation)
}

// ambiguous reports two paths that match a common request while neither is
// the more specific one, such as cases/{id}/note and cases/open/{id}. The
// host's router refuses to register such a pair.
func ambiguous(a, b string) bool {
	x, y := strings.Split(a, "/"), strings.Split(b, "/")
	if len(x) != len(y) {
		return false
	}
	var narrower, wider bool
	for i := range x {
		switch {
		case x[i] == y[i]:
		case y[i] == "{id}":
			narrower = true
		case x[i] == "{id}":
			wider = true
		default:
			return false
		}
	}
	return narrower && wider
}

// WithRoutes is called only by the composition root that compiles the
// Pack's application in. Neither metadata nor a request can add a route.
// A set the host could not mount is refused here, before any listener starts.
func (p *Pack) WithRoutes(routes ...Route) (*Pack, error) {
	if p == nil {
		return nil, errors.New("invalid domain pack")
	}
	seen := map[string]bool{}
	for i, r := range routes {
		if !r.valid() || seen[r.Operation] || seen[r.Method+" "+r.Path] {
			return nil, errors.New("invalid pack route")
		}
		for _, earlier := range routes[:i] {
			if earlier.Method == r.Method && ambiguous(earlier.Path, r.Path) {
				return nil, errors.New("invalid pack route")
			}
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
