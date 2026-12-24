package policy_test

import (
	"testing"

	"example.com/tessora/examples/procurement"
	"example.com/tessora/internal/policy"
)

func TestBaseExcludesLab(t *testing.T) {
	var base policy.DomainRoles
	p := policy.Principal{Tenant: "acme", Namespace: "dev", Actor: "alice"}
	for _, rule := range procurement.Roles() {
		p.Role = rule[0]
		if base.Allows(p, "acme/dev", rule[1], rule[2]) {
			t.Errorf("implicit grant %v", rule)
		}
	}
}

func TestLabRoles(t *testing.T) {
	lab, err := policy.NewDomainRoles(procurement.Roles())
	if err != nil {
		t.Fatal(err)
	}
	p := policy.Principal{Tenant: "acme", Namespace: "dev", Actor: "alice"}
	for _, rule := range procurement.Roles() {
		p.Role = rule[0]
		if !lab.Allows(p, "acme/dev", rule[1], rule[2]) ||
			lab.Allows(p, "other/dev", rule[1], rule[2]) ||
			lab.Allows(p, "acme/prod", rule[1], rule[2]) {
			t.Errorf("lab domain check failed for %v", rule)
		}
	}
	p.Role = "buyer"
	if lab.Allows(p, "acme/dev", "manager", "approve") {
		t.Fatal("buyer approved as manager")
	}
}

func TestIndependentRoles(t *testing.T) {
	rules := [][]string{{"editor", "article", "publish"}}
	editorial, err := policy.NewDomainRoles(rules)
	if err != nil {
		t.Fatal(err)
	}
	rules[0][0] = "viewer"
	var base policy.DomainRoles
	p := policy.Principal{Tenant: "acme", Namespace: "dev", Actor: "alice", Role: "editor"}
	if !editorial.Allows(p, "acme/dev", "article", "publish") || base.Allows(p, "acme/dev", "article", "publish") {
		t.Fatal("application grant was lost or leaked")
	}
	p.Role = "viewer"
	if editorial.Allows(p, "acme/dev", "article", "publish") {
		t.Fatal("input mutation changed permissions")
	}
	p.Role = "manager"
	if editorial.Allows(p, "acme/dev", "manager", "approve") {
		t.Fatal("unrelated application inherited lab roles")
	}
	for _, access := range []policy.Access{base, editorial} {
		p.Role = "designer"
		if !access.Allows(p, "acme/dev", "draft", "edit") || access.Allows(p, "acme/dev", "package", "manage") {
			t.Fatal("designer permissions changed")
		}
		p.Role = "admin"
		if !access.Allows(p, "acme/dev", "draft", "edit") || !access.Allows(p, "acme/dev", "package", "manage") {
			t.Fatal("admin permissions changed")
		}
		worker := p
		worker.Pool = "echo"
		if access.Allows(worker, "acme/dev", "draft", "edit") {
			t.Fatal("worker gained human access")
		}
	}
}

func TestInvalidGrantRejectsWholeMatrix(t *testing.T) {
	for _, invalid := range [][]string{{"editor", "article"}, {"", "article", "publish"}} {
		access, err := policy.NewDomainRoles([][]string{{"editor", "article", "read"}, invalid})
		if err == nil || access != nil {
			t.Fatal("invalid configuration yielded usable permissions")
		}
	}
}
