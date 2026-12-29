package author

import (
	"bytes"
	"errors"
	"example.com/tessora/sdk/go/pack"
	"strings"
	"testing"
)

func TestBoundary(t *testing.T) {
	b := Pair("meter", "Meter", "read", pack.Ports{"id": "string", "ok": "boolean"}, pack.Ports{"value": "string"})
	const uses = "meter.read@1.0.0"
	const good = `{"id":"a","ok":false}`
	count := 0
	f := func(in Object) (Object, error) { count++; return Object{"value": in["id"]}, nil }
	var w bytes.Buffer
	run := func(s string, h Handler) error { w.Reset(); return Serve(b, uses, nil, strings.NewReader(s), &w, h) }
	for _, s := range []string{"", "[]", good + good, good + strings.Repeat(" ", Limit-len(good)+1), string([]byte{0xff}) + good,
		`{"ok":false}`, `{"id":"","ok":false}`, `{"id":"a","ok":1}`, `{"id":"a","ok":false,"ok":true}`, `{"id":"a","ok":false,"actor":"x"}`, `{"id":"a\u0000","ok":false}`, `{"id":{},"ok":false}`} {
		if run(s, f) == nil || count != 0 || w.Len() != 0 {
			t.Fatal("bad input reached handler")
		}
	}
	for _, v := range []Object{nil, {"value": true}, {"value": "x", "extra": false}, {"other": "x"}, {"value": string([]byte{255})}, {"value": strings.Repeat("x", Limit)}} {
		if run(good, func(Object) (Object, error) { return v, nil }) == nil || w.Len() != 0 {
			t.Fatal("bad output released")
		}
	}
	if run(good, func(Object) (Object, error) { return Object{"value": "private"}, errors.New("failed") }) == nil || w.Len() != 0 {
		t.Fatal("handler error ignored")
	}
	if run(good+strings.Repeat(" ", Limit-len(good)), f) != nil || w.String() != "{\"value\":\"a\"}\n" || count != 1 {
		t.Fatal("boundary")
	}
	b.Editions[1].Tasks[1].Uses = "other.read@1.1.0"
	if run(good, f) == nil || w.Len() != 0 || count != 1 {
		t.Fatal("cross-pack declaration")
	}
}
