package policy

import (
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

var matrix = sync.OnceValues(func() (*casbin.Enforcer, error) {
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
	_, err = e.AddPolicies([][]string{
		{"designer", "draft", "edit"}, {"admin", "draft", "edit"}, {"admin", "package", "manage"},
		{"requester", "case", "write"}, {"manager", "case", "write"},
		{"manager", "manager", "read"}, {"manager", "manager", "approve"},
		{"delegate", "manager", "read"}, {"delegate", "manager", "approve"},
		{"buyer", "buyer", "read"}, {"buyer", "buyer", "claim"}, {"buyer", "buyer", "approve"},
		{"manager", "manager", "return"}, {"manager", "manager", "reject"}, {"delegate", "manager", "return"}, {"delegate", "manager", "reject"}, {"buyer", "buyer", "return"}, {"buyer", "buyer", "reject"},
		{"vendor", "bid", "read"}, {"vendor", "artifact", "download"},
	})
	return e, err
})

func (DomainRoles) Allows(p Principal, domain, resource, action string) bool {
	e, err := matrix()
	if err != nil || !p.Valid() || p.Pool != "" {
		return false
	}
	ok, err := e.Enforce(p.Tenant+"/"+p.Namespace, domain, p.Role, resource, action)
	return err == nil && ok
}
