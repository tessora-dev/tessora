package main

import "testing"

func TestDispatchPolicy045(t *testing.T) {
	names := []string{"acme", "beta"}
	off, e := parseDispatchPolicy("", names)
	if e != nil || off.gate != nil {
		t.Fatal("unexpected policy")
	}
	p, e := parseDispatchPolicy("64,4,beta:1:32,acme:2:48", names)
	if e != nil || p.gate == nil || p.pending != 4 {
		t.Fatal("policy", e)
	}
	for _, raw := range []string{
		"64,4,acme:1:1", "64,4,acme:1:1,acme:1:1", "64,4,acme:1:1,evil:1:1",
		"64,4,acme:1:1,beta:65:1", "64,4,acme:0:1,beta:1:1", "64,0,acme:1:1,beta:1:1",
		"64,33,acme:1:1,beta:1:1", "64,4,acme:1:0,beta:1:1", "64,4,acme:1:65,beta:1:1",
		"8,4,acme:1:8,beta:8:1", "64,4,acme:1:1,beta:1:1 ", "64,4,acme:1:1,beta:1:1:2",
		"10001,4,acme:1:1,beta:1:1", "-1,4,acme:1:1,beta:1:1",
	} {
		if _, err := parseDispatchPolicy(raw, names); err == nil {
			t.Errorf("accepted %q", raw)
		}
	}
	if _, err := parseDispatchPolicy("64,4,acme:1:32", names[:1]); err == nil {
		t.Fatal("silent single-tenant bypass")
	}
}
