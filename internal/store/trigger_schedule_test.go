package store

import (
	"testing"
	"time"
)

func TestTriggerCron(t *testing.T) {
	for _, tc := range []struct{ expr, start, want string }{
		{"0 0 29 2 *", "2096-03-01T00:00:00Z", "2104-02-29T00:00:00Z"},
		{"5,20,45 9-16/2 * * 1-5", "2026-12-26T07:00:00Z", "2026-12-28T09:05:00Z"},
		{"*/15 * * * *", "2026-12-26T07:00:01Z", "2026-12-26T07:15:00Z"},
	} {
		since, _ := time.Parse(time.RFC3339, tc.start)
		got, err := cronAt(tc.expr, since)
		if err != nil || got.Format(time.RFC3339) != tc.want {
			t.Fatal(tc, got, err)
		}
	}
	for _, expr := range []string{"* * * *", "*/0 * * * *", "0 0 31 2 *", "60 0 * * *", "0 0 1 * 1", "0 0 * * 7", "0 1-0 * * *"} {
		if _, err := cronAt(expr, time.Now()); err == nil {
			t.Fatal(expr)
		}
	}
}
