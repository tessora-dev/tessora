package verify

import (
	"os"
	"testing"

	"example.com/tessora/examples/procurement/replay"
	"example.com/tessora/internal/verify/driver"
)

func TestReviewSchedules(t *testing.T) {
	root := os.Getenv("TESSORA_VERIFY_ROOT")
	if root == "" {
		t.Skip("set TESSORA_VERIFY_ROOT to extracted spec")
	}
	f := readTree(root)
	keys := fixtureKeys(f)
	for _, raw := range f.list("acceptance/golden-matrix.json") {
		g := raw.(object)
		t.Run(g["id"].(string), func(t *testing.T) {
			defer func() {
				if p := recover(); p != nil {
					t.Fatal(p)
				}
			}()
			d := newReview(f, keys, g["profile"], []driver.Profile{replay.Application()})
			for _, cmd := range f.list(g["schedule"].(string)) {
				step := cmd.(object)
				if result := d.apply(commandInput(step)); result != step["expected"] {
					t.Fatalf("command %v got %v want %v", step["order"], result, step["expected"])
				}
			}
			rows := f.list(g["history"].(string))
			for n, row := range rows {
				if n >= len(d.rows) || hash(row) != hash(d.rows[n]) {
					t.Fatalf("sequence %d diverged at %s", n+1, row.(object)["kind"])
				}
			}
			if !d.matches(g) {
				t.Fatalf("state %s counts %v", d.state, d.counts)
			}
		})
	}
}
