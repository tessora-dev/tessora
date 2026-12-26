package pack_test

import (
	"example.com/tessora/examples/packs"
	"example.com/tessora/internal/kernel"
	"os"
	"strconv"
	"testing"
)

func TestTriage(t *testing.T) {
	raw, err := os.ReadFile("triage.yaml")
	if err != nil {
		t.Fatal(err)
	}
	old, err := packs.Load("maintenance@1.1.0")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = old.Compile(raw); err == nil {
		t.Fatal("old reader accepted new agent")
	}
	pack, err := packs.Load("maintenance@1.2.0")
	if err != nil {
		t.Fatal(err)
	}
	plan, err := pack.Compile(raw)
	if err != nil {
		t.Fatal(err)
	}
	const name = "maintenance.triage@1.0.0"
	if pin := plan.Lock()[name]; pin == "" || pin != pack.Manifest().Readers[name] {
		t.Fatal("missing agent pin")
	}
	loaded, err := pack.Compile(plan.Graph())
	if err != nil || loaded.Digest() != plan.Digest() {
		t.Fatal("reload", err)
	}
	i := 0
	reducer := kernel.Reducer{Plan: loaded, ID: func() string { i++; return strconv.Itoa(i) }}
	for text, expected := range map[string]string{"urgent: leak": "urgent", "service": "routine"} {
		s, err := reducer.Start(kernel.Object{"text": text, "defect": true})
		if err != nil || s.Status != "COMPLETED" || s.Summary["action"] != "hold" || s.Summary["priority"] != expected {
			t.Fatal(s, err)
		}
	}
}
