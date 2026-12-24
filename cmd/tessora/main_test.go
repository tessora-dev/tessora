package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestValidate(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
	}{{"fork", 0}, {"procurement", 2}, {"missing", 2}} {
		var out, stderr bytes.Buffer
		status := run([]string{"validate", "--json", "../../examples/" + tc.name + ".yaml"}, &out, &stderr)
		var r report
		if status != tc.status || stderr.Len() != 0 || json.Unmarshal(out.Bytes(), &r) != nil || r.ID == "" || r.Diagnostics == nil {
			t.Fatal(status, out.String(), stderr.String())
		}
		if status == 0 && (r.Nodes != 5 || len(r.Lock) != 2 || len(r.Diagnostics) != 0) {
			t.Fatal(r)
		}
		if status == 2 && len(r.Diagnostics) != 1 {
			t.Fatal(r)
		}
	}
}

func TestShipmentProfile(t *testing.T) {
	for _, name := range []string{"", "maintenance", "unknown"} {
		t.Setenv("TESSORA_DOMAIN_PACK", name)
		if run([]string{"validate", "../../examples/shipment.yaml"}, &bytes.Buffer{}, &bytes.Buffer{}) != 2 {
			t.Fatal("unexpected shipment support", name)
		}
	}
	t.Setenv("TESSORA_DOMAIN_PACK", "procurement")
	var out, stderr bytes.Buffer
	if run([]string{"validate", "../../examples/shipment.yaml"}, &out, &stderr) != 0 || !bytes.HasPrefix(out.Bytes(), []byte("valid B03 workflow (5 reachable nodes")) {
		t.Fatal(out.String(), stderr.String())
	}
}

func TestHistoryProfileCLI(t *testing.T) {
	root := os.Getenv("TESSORA_VERIFY_ROOT")
	if root == "" {
		t.Skip("set TESSORA_VERIFY_ROOT to extracted spec")
	}
	profile := "../../profiles/history-v1"
	path := filepath.Join(t.TempDir(), "result.json")
	args := []string{"check-history-profile", "--root", root, "--profile", profile, "--report", path}
	var out, stderr bytes.Buffer
	if code := run(args, &out, &stderr); code != 2 {
		t.Fatalf("expected missing sandbox, got %d %s %s", code, out.String(), stderr.String())
	}
	raw, err := os.ReadFile(path)
	var result struct {
		Profile, Outcome, Reason string
		ReleaseEligible          *bool
		Exit                     int
	}
	if err != nil || json.Unmarshal(raw, &result) != nil || result.Profile != "history-v1" || result.Outcome != "BLOCKED" || result.Exit != 2 || result.Reason != "replay_unavailable" || result.ReleaseEligible == nil || *result.ReleaseEligible {
		t.Fatal("unexpected profile report", err, result)
	}
}

func TestHistoryProfileCLIRefusals(t *testing.T) {
	root, profile := t.TempDir(), t.TempDir()
	path := filepath.Join(t.TempDir(), "existing.json")
	const before = "original"
	if err := os.WriteFile(path, []byte(before), 0600); err != nil {
		t.Fatal(err)
	}
	var out, stderr bytes.Buffer
	args := []string{"check-history-profile", "--root", root, "--profile", profile, "--report", path}
	for _, bad := range [][]string{
		args, // never overwrite an existing report
		{"check-history-profile", "--root", root, "--profile", profile, "--report", filepath.Join(t.TempDir(), "unused.json"), "--schedule-correction", "confirm-before-claim-v1"},
		{"check-history-profile", "--root", root, "--profile", profile, "--report", filepath.Join(profile, "unsafe.json")},
		{"verify", "histories", "--root", root, "--profile", profile, "--report", filepath.Join(t.TempDir(), "strict.json")},
	} {
		if run(bad, &out, &stderr) != 3 {
			t.Fatal("unsafe arguments or report overwrite", bad)
		}
	}
	after, err := os.ReadFile(path)
	if err != nil || string(after) != before {
		t.Fatal("report changed")
	}
}
