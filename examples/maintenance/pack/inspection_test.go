package pack_test

import (
	"bytes"
	"os"
	"strconv"
	"testing"

	"example.com/tessora/examples/packs"
	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/policy"
)

func TestInspection(t *testing.T) {
	src, err := os.ReadFile("inspection.yaml")
	if err != nil {
		t.Fatal(err)
	}
	p, err := packs.Load("maintenance")
	if err != nil {
		t.Fatal(err)
	}
	u := policy.Principal{Actor: "alice", Tenant: "acme", Namespace: "lab", Role: "technician"}
	if !p.Allows(u, "acme/lab", "inspection", "read") || p.Allows(u, "other/lab", "inspection", "read") || p.Allows(u, "acme/lab", "inspection", "edit") {
		t.Fatal("technician scope")
	}
	plan, err := p.Compile(src)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Lock()) != 1 || len(plan.Lock()["maintenance.inspection@1.0.0"]) != 64 {
		t.Fatal(plan.Lock())
	}
	for _, name := range []string{"", "procurement", "maintenance"} {
		host, err := packs.Load(name)
		if err != nil {
			t.Fatal(err)
		}
		if name != "maintenance" {
			for _, graph := range [][]byte{src, plan.Graph()} {
				if _, err := host.Compile(graph); err == nil {
					t.Fatalf("accepted by %q", name)
				}
			}
			continue
		}
		q, err := host.Compile(plan.Graph())
		if err != nil || q.Digest() != plan.Digest() || q.LockDigest() != plan.LockDigest() {
			t.Fatal("reload", err)
		}
		seq := 0
		r := kernel.Reducer{Plan: q, ID: func() string { seq++; return strconv.Itoa(seq) }}
		for _, tc := range []struct {
			defect         bool
			status, action string
		}{{false, "COMPLETED", "pass"}, {true, "REJECTED", "hold"}} {
			s, err := r.Start(kernel.Object{"defect": tc.defect})
			if err != nil || s.Status != tc.status || s.Summary["action"] != tc.action {
				t.Fatal(tc, s, err)
			}
		}
		for _, bad := range []kernel.Object{{}, {"defect": "false"}, {"defect": nil}} {
			if _, err := r.Start(bad); err != kernel.ErrInput {
				t.Fatal(bad, err)
			}
		}
	}
	for _, bad := range []string{"$input.unknown", "'false'"} {
		if _, err := p.Compile(bytes.Replace(src, []byte("$input.defect"), []byte(bad), 1)); err == nil {
			t.Fatal(bad)
		}
	}
}
