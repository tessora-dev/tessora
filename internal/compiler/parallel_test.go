package compiler

import (
	"strings"
	"testing"
)

func TestParallelContracts(t *testing.T) {
	base := strings.Replace(fixture(t), "kind: join", "kind: join\n  uses: all", 1)
	if _, err := Compile([]byte(base)); err != nil {
		t.Fatal(err)
	}
	for _, policy := range []string{"any", "quorum:1", "quorum:3", "quorum:0", "quorum:01", "latest"} {
		src := strings.Replace(base, "uses: all", "uses: "+policy, 1)
		if _, err := Compile([]byte(src)); err == nil {
			t.Fatalf("unsafe export or invalid policy: %s", policy)
		}
	}
	for _, src := range []string{
		strings.Replace(base, "right: echo", "right: count", 1),
		strings.Replace(base, "ok: both", "ok: done", 1),
		strings.Replace(base, "ok: both", "ok: echo", 1),
		strings.Replace(base, "ok: done", "ok: split", 1),
		strings.Replace(base, "text: $input.text", "text: $nodes.echo.output.text", 1),
	} {
		if _, err := Compile([]byte(src)); err == nil {
			t.Fatal(src)
		}
	}
}
