package main

import (
	"encoding/json"
	"os"
	"testing"

	"example.com/tessora/internal/policy"
	"example.com/tessora/internal/studio"
)

func TestERPRequiresIdentity(t *testing.T) {
	if p, err := configuredApplication("procurement", "fixture", "", ""); p != nil || err == nil {
		t.Fatal("silently disabled ERP")
	}
	if _, err := configuredApplication("procurement", "fixture", "", "https://issuer.invalid"); err != nil {
		t.Fatal(err)
	}
}

func TestDomainPackConfiguration(t *testing.T) {
	for _, name := range []string{"unknown", "Procurement", " procurement", "./maintenance", "$(echo procurement)"} {
		if p, err := configuredPack(name, "", ""); err == nil || p != nil {
			t.Fatalf("accepted %q", name)
		}
	}
	for _, name := range []string{"", "maintenance", "procurement"} {
		for _, args := range [][2]string{{"fixture", ""}, {"", "shipment"}, {"fixture", "shipment"}} {
			p, err := configuredPack(name, args[0], args[1])
			if (err == nil) != (name == "procurement") || (err != nil && p != nil) {
				t.Fatalf("fixture configuration %q: %v", name, err)
			}
		}
	}
}

func TestDomainPackIsolation(t *testing.T) {
	shipment, err := os.ReadFile("../../examples/shipment.yaml")
	if err != nil {
		t.Fatal(err)
	}
	fork, err := os.ReadFile("../../examples/fork.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"", "procurement", "maintenance"} {
		t.Run("pack_"+name, func(t *testing.T) {
			p, err := configuredPack(name, "", "")
			if err != nil || p.ID() != name {
				t.Fatal(name, err)
			}
			if _, err = p.Compile(fork); err != nil {
				t.Fatal(err)
			}
			if _, err = p.Compile(shipment); (err == nil) != (name == "procurement") {
				t.Fatalf("shipment: %v", err)
			}
			for _, tc := range []struct {
				role, resource, action string
				want                   bool
			}{
				{"manager", "manager", "approve", name == "procurement"},
				{"delegate", "manager", "read", name == "procurement"},
				{"buyer", "buyer", "claim", name == "procurement"},
				{"technician", "inspection", "read", name == "maintenance"},
				{"designer", "draft", "edit", true},
				{"technician", "draft", "edit", false},
				{"designer", "manager", "approve", false},
			} {
				u := policy.Principal{Actor: "alice", Tenant: "acme", Namespace: "lab", Role: tc.role}
				if p.Allows(u, "acme/lab", tc.resource, tc.action) != tc.want || p.Allows(u, "other/lab", tc.resource, tc.action) || p.Allows(u, "acme/other", tc.resource, tc.action) {
					t.Errorf("grant %v", tc)
				}
				u.Pool = "echo"
				if p.Allows(u, "acme/lab", tc.resource, tc.action) {
					t.Errorf("worker grant %v", tc)
				}
			}
			if (p.SignalSource() == "shipment") != (name == "procurement") {
				t.Fatal("shipment alert scope")
			}
			if p.HasReaders("manager") != (name == "procurement") || p.HasReaders("inspection") != (name == "maintenance") {
				t.Fatal("reminder scope")
			}
			for _, tc := range []struct{ instruction, owner, status string }{
				{"Add legal review for software licenses before executive approval.", "procurement", "ALREADY_COVERED"},
				{"Add legal review for software licenses", "procurement", "ALREADY_COVERED"},
				{"Suggest an equipment inspection checklist.", "maintenance", "CHECKLIST"},
				{"Publish this workflow", "none", ""},
			} {
				if _, ok := studio.Proposal(nil, tc.instruction, nil); ok {
					t.Fatal("core accepted", tc.instruction)
				}
				out, ok := p.Proposal(tc.instruction)
				if ok != (name == tc.owner) || ok && (out["status"] != tc.status || len(out["operations"].([]map[string]any)) != 0) {
					t.Fatal(tc, out)
				}
			}
			if p == nil {
				return
			}
			d := p.Studio()
			if d.ID != name || d.Version == "" || d.Title == "" || len(d.Suggestions) != 1 {
				t.Fatal(d)
			}
			if _, ok := p.Proposal(d.Suggestions[0].Instruction); !ok {
				t.Fatal("unusable suggestion")
			}
			d.Suggestions[0].Label = ""
			if p.Studio().Suggestions[0].Label == "" {
				t.Fatal("mutable metadata")
			}
			raw, err := json.Marshal(p.Studio())
			var wire map[string]any
			if err != nil || json.Unmarshal(raw, &wire) != nil || len(wire) != 4 || len(wire["suggestions"].([]any)[0].(map[string]any)) != 2 {
				t.Fatal(string(raw), err)
			}
		})
	}
}
