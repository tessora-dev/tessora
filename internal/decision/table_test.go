package decision

import (
	"reflect"
	"testing"
)

func TestT19(t *testing.T) {
	for _, v := range []struct{ amount, currency, want string }{
		{"49999", "TWD", "none"}, {"50000", "TWD", "head"}, {"999999", "TWD", "head"}, {"1000000", "TWD", "executive"}, {"50000", "USD", ""}, {"001", "TWD", ""}, {"18446744073709551616", "TWD", ""}} {
		_, out, err := Evaluate(Award, map[string]any{"amount": v.amount, "currency": v.currency})
		if v.want == "" {
			if err != Blocked {
				t.Fatal(v, err)
			}
			continue
		}
		if err != nil || out["role"] != v.want {
			t.Fatal(v, out, err)
		}
		edge, _, err := Evaluate(Route, out)
		if err != nil || edge != v.want {
			t.Fatal(edge, err)
		}
	}
	table := award()
	table.Rules = append(table.Rules, table.Rules[0])
	if _, err := table.Unique("1", "TWD"); err != Blocked {
		t.Fatal("overlap")
	}
	table.Rules = nil
	if _, err := table.Unique("1", "TWD"); err != Blocked {
		t.Fatal("gap")
	}
	_, out, err := Evaluate(Supplement, map[string]any{"overrun": true, "restricted": false, "software": true})
	if err != nil || !reflect.DeepEqual(out["roles"], []string{"finance", "legal"}) {
		t.Fatal(out, err)
	}
}
