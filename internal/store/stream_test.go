package store

import (
	"example.com/tessora/internal/kernel"
	"math"
	"testing"
)

func TestPrefixNegativeZero(t *testing.T) {
	minus := math.Copysign(0, -1)
	makeEvent := func(n float64) []kernel.Event {
		return []kernel.Event{{Sequence: 1, ID: "id", Type: "RUN_COMPLETED", Data: Object{"output": Object{"n": n, "items": []any{n, "-0", Object{"nested": n}}}}}}
	}
	events := makeEvent(minus)
	canonical, err := normalized(events)
	if err != nil {
		t.Fatal(err)
	}
	var p livePrefix
	if p.extend(canonical) != nil || !p.matches(makeEvent(0)) || !math.Signbit(events[0].Data["output"].(Object)["n"].(float64)) {
		t.Fatal("jsonb numeric zero mismatch")
	}
}
