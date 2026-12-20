package shadow

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

func root(t *testing.T) string {
	t.Helper()
	r := os.Getenv("TESSORA_VERIFY_ROOT")
	if r == "" {
		t.Skip("TESSORA_VERIFY_ROOT required")
	}
	return r + "/frozen/tessora-0.4.7-errata-2"
}
func TestForkReader(t *testing.T) {
	r := root(t)
	src, e := os.ReadFile(r + "/examples/fork.yaml")
	if e != nil {
		t.Fatal(e)
	}
	a, d := Compile(src, r)
	if d != nil {
		t.Fatal(d)
	}
	if a.IR != "sha256:f96281979ecf89a981c8b96192d20df4088424bb5f064be537009857cb1d9765" || len(a.Levels) != 4 {
		t.Fatal(a.IR)
	}
	b, d := Compile(append(bytes.SplitN(src, []byte("\n"), 2)[1], []byte("apiVersion: tessora.io/v1alpha3\n")...), r)
	if d != nil || b.IR != a.IR {
		t.Fatal(d)
	}
	for _, c := range []struct{ old, new, code, path string }{
		{"inputs.text", "inputs.missing", "BIND", "/nodes/1/bind/text"},
		{"inputs.text", "steps.echo.text", "ANCESTRY", "/nodes/1/bind/text"},
		{"text: Text", "text: Count", "TYPE", "/nodes/1/bind/text"},
		{"- entry", "- join", "CYCLE", "/nodes/1/needs"},
		{"name:", "name: x\nname:", "DUPLICATE", "/name"},
		{"text: Text", "text: yes", "AMBIGUOUS", "/inputs/text"},
		{"text: Text", "text: &x Text", "TAG_ALIAS", "/inputs/text"},
		{"name: fork", "name: other", "PROFILE", "/name"},
	} {
		_, d := Compile([]byte(strings.Replace(string(src), c.old, c.new, 1)), r)
		if d == nil || d.Code != c.code || d.Pointer != c.path {
			t.Errorf("%s: %v", c.new, d)
		}
	}
}

func TestPublicationBounds(t *testing.T) {
	defaults, ceiling := obj{}, obj{}
	for _, k := range fields {
		defaults[k] = float64(3)
		ceiling[k] = float64(2)
	}
	v, d := resolve(defaults, ceiling, obj{"maxAttempts": float64(2)})
	if d != nil || v["maxAttempts"] != float64(2) {
		t.Fatal(v, d)
	}
	_, d = resolve(defaults, ceiling, obj{"maxAttempts": float64(4)})
	if d == nil || d.Pointer != "/limits/maxAttempts" {
		t.Fatal(d)
	}
	defaults["maxAttempts"] = float64(8)
	ceiling["maxAttempts"] = float64(16)
	v, d = resolve(defaults, ceiling, nil)
	if d != nil || v["maxAttempts"] != float64(8) {
		t.Fatal(v, d)
	}
	if _, d := resolve(nil, ceiling, nil); d == nil {
		t.Fatal("missing defaults")
	}
}

func TestClosedPorts(t *testing.T) {
	text := obj{"type": "string"}
	nullable := obj{"type": []any{"string", "null"}}
	if assignable(nullable, text) || assignable(obj{"type": "array", "items": text}, obj{"type": "array", "items": obj{"type": "boolean"}}) {
		t.Fatal("unsafe assignment")
	}
	for _, child := range []obj{{"type": "integer"}, {"type": "string", "unknown": true}} {
		if d := portable(obj{"type": "array", "items": child}, "/types/T"); d == nil || d.Pointer != "/types/T/items" {
			t.Fatal(d)
		}
	}
}
