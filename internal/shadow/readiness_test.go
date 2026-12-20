package shadow

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"strings"
	"testing"

	"example.com/tessora/internal/verify"
)

// Inventory checks establish traceability only. They cannot close a runtime case.
func TestWaveBInputs(t *testing.T) {
	f, e := verify.FrozenFiles(root(t))
	check(t, e)
	var scenarios []struct{ ID, Given, When, Expect, Forbid string }
	check(t, json.Unmarshal(f["acceptance/scenarios.json"], &scenarios))
	cases := map[string]bool{}
	for _, v := range scenarios {
		if v.ID == "" || cases[v.ID] || v.Given == "" || v.When == "" || v.Expect == "" || v.Forbid == "" {
			t.Fatal("invalid oracle", v.ID)
		}
		cases[v.ID] = true
	}
	if len(cases) != 227 {
		t.Fatal(len(cases))
	}
	var tickets []struct {
		Ticket, Depends              string
		RequiredFiles, RequiredCases []string
	}
	check(t, json.Unmarshal(f["planning/readiness.json"], &tickets))
	ready := map[string]bool{"–": true}
	for _, id := range []string{"F01", "F02", "F03", "F04", "F05", "F10", "F06", "F07", "F09", "F08", "F11", "F12", "K01", "K02"} {
		for _, ticket := range tickets {
			if ticket.Ticket != id {
				continue
			}
			for _, dep := range strings.Split(ticket.Depends, ",") {
				if !ready[dep] {
					t.Fatalf("%s missing %s", id, dep)
				}
			}
			for _, name := range ticket.RequiredFiles {
				if len(f[name]) == 0 {
					t.Fatal(id, name)
				}
			}
			for _, c := range ticket.RequiredCases {
				if !cases[c] {
					t.Fatal(id, c)
				}
			}
			ready[id] = true
		}
		if !ready[id] {
			t.Fatal(id)
		}
	}
	for i := 1; i <= 6; i++ {
		if !strings.Contains(string(f["planning/review-matrix.tsv"]), fmt.Sprintf("\nE-B%d\t", i)) {
			t.Fatal("missing blocker", i)
		}
	}
	freeze := object(f["planning/core-freeze.json"])
	for name, digest := range freeze["ddlSha256"].(obj) {
		if fmt.Sprintf("%x", sha256.Sum256(f[name])) != digest {
			t.Fatal(name)
		}
	}
	if !compatible(f) {
		t.Fatal("core drift")
	}
	changed := maps.Clone(f)
	var catalog []obj
	check(t, json.Unmarshal(f["contracts/event-catalog.json"], &catalog))
	changed["contracts/event-catalog.json"] = jsonBytes(append(catalog, obj{"revision": 3, "kind": "Extra"}))
	if compatible(changed) {
		t.Fatal("accepted future event under revision 3")
	}
	ids := object(f["examples/identifiers.json"])
	for _, token := range []string{"*", "demo.>", "other.*"} {
		ids["subjectToken"] = token
		if verify.FixtureShape(jsonBytes(ids), f["contracts/identifiers.schema.json"]) {
			t.Fatal(token)
		}
	}
}
func TestLockSubstitution(t *testing.T) {
	f, e := verify.FrozenFiles(root(t))
	check(t, e)
	catalog := object(f["examples/catalog.json"])
	lock := object(f["examples/fork-release.json"])["payload"].(obj)
	caps := map[string]string{}
	for _, n := range []string{"count", "echo"} {
		caps[n] = hash(catalog[n+"@1.0.0"])
	}
	for _, file := range []string{"defaults-count", "resource-class", "administrative-ceiling"} {
		changed := maps.Clone(f)
		name := "examples/" + file + ".json"
		v := object(f[name])
		v["revision"] = 2
		changed[name] = jsonBytes(v)
		if execution(changed, catalog, lock, caps) == nil {
			t.Fatal(file)
		}
	}
	catalog["count@1.0.0"].(obj)["image"] = hash("other")
	if execution(f, catalog, lock, caps) == nil {
		t.Fatal("image substitution")
	}
}
