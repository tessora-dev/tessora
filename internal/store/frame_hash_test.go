package store

import (
	"math"
	"testing"

	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/registry"
)

func TestFrameHashCompatibility(t *testing.T) {
	s := kernel.State{Input: Object{"Events": nil, "html": "<script>\n&"}, Status: "CONTINUED",
		Segment: &kernel.Segment{Number: 2, Previous: "first"}}
	for i, data := range []Object{
		nil, {}, {"array": []any{nil, true, math.Copysign(0, -1), 9007199254740991.0, 1e-7, 1e21}},
		{"\U0001f642": "繁體中文", "\ufffd": "\u2028", "Events": nil, "nested": Object{"Events": []any{1, 2}}},
	} {
		s.Events = append(s.Events, kernel.Event{Sequence: i + 1, Type: "STEP", ID: "<a>", Data: data})
		run := "測試/\"<run>"
		want, err := registry.Digest(s)
		if err != nil {
			t.Fatal(err)
		}
		legacy, err := registry.Digest([]any{run, s.Events})
		if err != nil {
			t.Fatal(err)
		}
		d, err := checkpointHash(s)
		if err != nil {
			t.Fatal(err)
		}
		old, err := legacyHash(run)
		if err != nil {
			t.Fatal(err)
		}
		for _, ev := range s.Events {
			if err = d.add(ev); err != nil {
				t.Fatal(err)
			}
			if err = old.add(ev); err != nil {
				t.Fatal(err)
			}
		}
		if d.finish() != want || old.finish() != legacy {
			t.Fatalf("incompatible encoding at %d", i)
		}
	}
}
