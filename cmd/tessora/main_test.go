package main

import (
	"bytes"
	"encoding/json"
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
	var out, stderr bytes.Buffer
	if run([]string{"validate", "../../examples/shipment.yaml"}, &out, &stderr) != 0 || !bytes.HasPrefix(out.Bytes(), []byte("valid B03 workflow (5 reachable nodes")) {
		t.Fatal(out.String(), stderr.String())
	}
}
