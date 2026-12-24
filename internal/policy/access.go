package policy

import (
	"errors"
	"slices"
	"sync"

	"github.com/casbin/casbin/v2"
	"github.com/casbin/casbin/v2/model"
)

// Roles come from a locked directory row in the requested domain. Only
// the static permission matrix is cached, never a person's membership.
type Access interface {
	Allows(Principal, string, string, string) bool
}
type DomainRoles struct{}

var base = sync.OnceValues(func() (Access, error) { return NewDomainRoles(nil) })

func (DomainRoles) Allows(p Principal, domain, resource, action string) bool {
	access, err := base()
	return err == nil && access.Allows(p, domain, resource, action)
}

type domainAccess struct{ matrix *casbin.Enforcer }

// NewDomainRoles snapshots trusted application grants at assembly time.
// Each row names a role, resource and action. Membership stays request-local.
func NewDomainRoles(extra [][]string) (Access, error) {
	m, err := model.NewModelFromString(`[request_definition]
r = dom, membership, role, resource, action
[policy_definition]
p = role, resource, action
[policy_effect]
e = some(where (p.eft == allow))
[matchers]
m = r.dom == r.membership && r.role == p.role && r.resource == p.resource && r.action == p.action`)
	if err != nil {
		return nil, err
	}
	e, err := casbin.NewEnforcer(m)
	if err != nil {
		return nil, err
	}
	rules := [][]string{
		{"designer", "draft", "edit"}, {"admin", "draft", "edit"}, {"admin", "package", "manage"},
	}
	for _, rule := range extra {
		if len(rule) != 3 || slices.Contains(rule, "") {
			return nil, errors.New("invalid application grant")
		}
		rules = append(rules, slices.Clone(rule))
	}
	ok, err := e.AddPolicies(rules)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errors.New("application grants rejected")
	}
	return domainAccess{matrix: e}, nil
}

func (a domainAccess) Allows(p Principal, domain, resource, action string) bool {
	if !p.Valid() || p.Pool != "" {
		return false
	}
	ok, err := a.matrix.Enforce(p.Tenant+"/"+p.Namespace, domain, p.Role, resource, action)
	return err == nil && ok
}
