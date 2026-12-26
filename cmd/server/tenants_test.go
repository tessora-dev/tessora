package main

import (
	"strings"
	"testing"
)

func TestExtraTenants(t *testing.T) {
	for _, raw := range []string{"acme", "other,acme", "north,north", "other,", "Other", "a..b", "../db", "b/role", "north, south", "*", strings.Repeat("a", 32)} {
		if _, err := extraTenants(raw, "acme"); err == nil {
			t.Fatal(raw)
		}
	}
	for _, raw := range []string{"", "north", "east_2,south"} {
		got, e := extraTenants(raw, "acme")
		if e != nil || strings.Join(got, ",") != raw {
			t.Fatal(raw, e)
		}
	}
}
