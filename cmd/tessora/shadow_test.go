package main

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"
)

func TestVersionDispatch(t *testing.T) {
	root := os.Getenv("TESSORA_VERIFY_ROOT")
	if root == "" {
		t.Skip("set TESSORA_VERIFY_ROOT")
	}
	root += "/frozen/tessora-0.4.7-errata-2"
	fork := root + "/examples/fork.yaml"
	for _, tc := range []struct {
		args   []string
		status int
	}{
		{[]string{"validate", "--json", fork}, 2},
		{[]string{"validate", "--json", "--profile", "tessora.io/v1alpha3", "--root", root, "../../examples/fork.yaml"}, 2},
		{[]string{"validate", "--json", "--profile", "tessora.io/v1alpha4", "--root", root, fork}, 2},
		{[]string{"validate", "--json", "--profile", "tessora.io/v1alpha3", "--root", root, fork}, 0},
	} {
		var out, stderr bytes.Buffer
		var r report
		if code := run(tc.args, &out, &stderr); code != tc.status || json.Unmarshal(out.Bytes(), &r) != nil {
			t.Fatal(code, out.String(), stderr.String())
		}
		if tc.status == 0 && (r.Nodes != 5 || r.LockDigest != "sha256:86f5fa6a180bc8ee410317f00928d3b365dd0e52c5ab0b9ca0795a667c8bbd28") {
			t.Fatal(r)
		}
	}
}
