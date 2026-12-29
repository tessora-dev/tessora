package compiler

import (
	"strings"
	"testing"
)

func TestAdvancedBounds(t *testing.T) {
	must := func(src string) *Plan {
		t.Helper()
		p, err := Compile([]byte(src))
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	echo := readBatch(t, "echo-row")
	leaf := must(echo)
	nested := must(readBatch(t, "nested-batch"))
	if !nested.AcceptsChild(leaf) || nested.Dependencies()[leaf.Digest()] != 4*3*8*2 {
		t.Fatal(nested.Dependencies())
	}
	base := readBatch(t, "ordered-batch")
	for _, test := range []struct {
		name, src string
		accept    bool
	}{
		{"valid", strings.Replace(echo, "echo_row", "undo_echo", 1), true},
		{"incompatible", strings.Replace(echo, "position: {type: integer}", "position: {type: string}", 1), false},
		{"untyped", readBatch(t, "fork"), false},
	} {
		t.Run(test.name, func(t *testing.T) {
			handler := must(test.src)
			add := "compensate: release:" + handler.Digest() + "\n    input:"
			src := strings.Replace(base, "input:", add, 1)
			p := must(src)
			if !p.MixedComposition() || !p.AcceptsChild(leaf) || p.AcceptsChild(handler) != test.accept || p.Dependencies()[handler.Digest()] != 1 {
				t.Fatal("invalid handler admission", p.Dependencies())
			}
			for _, bad := range []string{strings.Replace(src, "input:", "restarts: 1\n    input:", 1), strings.Replace(src, "kind: call", "kind: map", 1)} {
				if _, err := Compile([]byte(bad)); err == nil {
					t.Fatal("unsafe compensation")
				}
			}
		})
	}
}
