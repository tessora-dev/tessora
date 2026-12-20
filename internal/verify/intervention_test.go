package verify

import (
	"os"
	"testing"
)

func TestInterventions(t *testing.T) {
	root := os.Getenv("TESSORA_VERIFY_ROOT")
	if root == "" {
		t.Skip("set TESSORA_VERIFY_ROOT to extracted spec")
	}
	f := readTree(root)
	keys := fixtureKeys(f)
	for _, raw := range f.list(frozen + "acceptance/golden-matrix.json") {
		g := raw.(object)
		t.Run(g["file"].(string), func(t *testing.T) {
			defer func() {
				if p := recover(); p != nil {
					t.Fatal(p)
				}
			}()
			s := f.obj(frozen + g["schedule"].(string))
			d := intervention{inputs: interventionInputs(f), keys: keys}
			d.drive(s)
			rows := f.list(frozen + g["file"].(string))
			if g["file"] == "examples/history-publish-lost.json" {
				// The frozen schedule places claim before lookup at 4000 ms.
				// Reversing only those two independent inputs in a disposable
				// schedule must account for the entire discrepancy.
				if hash(d.rows) == g["digest"] || !d.countersMatch(g) || pointer(d.rows[10], "/event/kind") != "IncidentClaimed" || pointer(rows[10], "/event/kind") != "EffectObserved" {
					t.Fatal("unexpected ordering")
				}
				steps := s["steps"].([]any)
				steps[5], steps[6] = steps[6], steps[5]
				steps[5].(object)["order"] = float64(6)
				steps[6].(object)["order"] = float64(7)
				d = intervention{inputs: interventionInputs(f), keys: keys}
				d.drive(s)
			}
			if hash(d.rows) != g["digest"] || !d.countersMatch(g) {
				t.Fatal("digest or counters")
			}
		})
	}
}

func TestRejectOrderBeforeStart(t *testing.T) {
	root := os.Getenv("TESSORA_VERIFY_ROOT")
	if root == "" {
		t.Skip("set TESSORA_VERIFY_ROOT to extracted spec")
	}
	f := readTree(root)
	s := f.obj(frozen + "acceptance/schedules/fork-history.json")
	s["steps"].([]any)[2].(object)["order"] = float64(2)
	d := intervention{inputs: interventionInputs(f), keys: fixtureKeys(f)}
	defer func() {
		if recover() != (result{1, "intervention_order"}) || len(d.rows) != 0 {
			t.Fatal("order validation too late")
		}
	}()
	d.drive(s)
}
