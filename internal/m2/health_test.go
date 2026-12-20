package m2

import (
	"bytes"
	"strings"
	"testing"
)

func TestBoundedMetrics(t *testing.T) {
	var days [8]storageDay
	for i := range days {
		days[i] = storageDay{int64(i), int64(i) * 100, 4000}
	}
	days[7].Bytes += 100
	for _, tc := range []struct {
		free  int64
		level string
	}{{6000, "normal"}, {5999, "warning"}, {1400, "warning"}, {1399, "critical"}, {200, "shed"}} {
		days[7].Free = tc.free
		f, e := capacity(days)
		if e != nil || f.Level != tc.level || f.DailyGrowth != 200 {
			t.Fatal(f, e)
		}
	}
	days[7].Rows = 2
	if _, e := capacity(days); e == nil {
		t.Fatal("lost inventory")
	}
	if (health{Headroom: -1}).dispatchable() || (health{DuplicateEffects: 1}).dispatchable() {
		t.Fatal("unsafe dispatch")
	}
	var buf bytes.Buffer
	if (health{}).export(&buf) != nil || strings.Count(buf.String(), "\n") != 11 {
		t.Fatal("metric set")
	}
}
