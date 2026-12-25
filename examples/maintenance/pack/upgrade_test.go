package pack_test

import (
	"example.com/tessora/examples/packs"
	"example.com/tessora/internal/kernel"
	"os"
	"testing"
)

func TestPackReaders(t *testing.T) {
	old, e := packs.Load("maintenance")
	if e != nil {
		t.Fatal(e)
	}
	newer, e := packs.Load("maintenance@1.1.0")
	if e != nil {
		t.Fatal(e)
	}
	src, e := os.ReadFile("inspection.yaml")
	if e != nil {
		t.Fatal(e)
	}
	if old.Selector() != "maintenance@1.0.0" || old.Manifest().Digest == newer.Manifest().Digest {
		t.Fatal("default or pin")
	}
	manifest := old.Manifest()
	manifest.Readers["maintenance.inspection@1.0.0"] = "changed"
	if old.Manifest().Digest != manifest.Digest {
		t.Fatal("mutable manifest")
	}
	a, e := old.Compile(src)
	if e != nil {
		t.Fatal(e)
	}
	b, e := newer.Compile(a.Graph())
	if e != nil || b.Digest() != a.Digest() || b.LockDigest() != a.LockDigest() {
		t.Fatal("legacy lock changed", e)
	}
	raw, e := os.ReadFile("inspection-v11.yaml")
	if e != nil {
		t.Fatal(e)
	}
	if _, err := old.Compile(raw); err == nil {
		t.Fatal("old reader interpreted a new capability")
	}
	next, e := newer.Compile(raw)
	if e != nil {
		t.Fatal(e)
	}
	if next.LockDigest() == a.LockDigest() {
		t.Fatal("unversioned change")
	}
	for _, tc := range []struct {
		fault, overdue bool
		want           string
	}{{false, false, "pass"}, {false, true, "hold"}, {true, false, "hold"}, {true, true, "hold"}} {
		seq := 0
		r := kernel.Reducer{Plan: next, ID: func() string { seq++; return string(rune('a' + seq)) }}
		s, e := r.Start(kernel.Object{"defect": tc.fault, "overdue": tc.overdue})
		if e != nil || s.Summary["action"] != tc.want {
			t.Fatal(tc, e, s.Summary)
		}
	}
}
