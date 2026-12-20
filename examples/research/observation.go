package research

import (
	"encoding/json"
	"strings"

	"example.com/tessora/internal/native"
)

// Observation projects scripted outcomes onto fixture schedule timestamps.
// Calls, cost and holds are checked separately against measured counters.
// Only Compare may read the expected history, after the driver has stopped.
type Observation struct {
	actions  []string
	outcomes []string
}

func (o *Observation) Record(action, result string) {
	o.actions = append(o.actions, action)
	o.outcomes = append(o.outcomes, result)
}

func (o Observation) Compare(files map[string][]byte, revoked bool, calls int, cost, held int64) (string, error) {
	name := "vendors"
	if revoked {
		name = "blockedmail"
	}
	var scenario struct {
		Schedule []struct {
			Action, At string
			Order      int
		}
		History                    []object
		State                      string
		ProviderCalls              int
		UsedMicroUSD, HeldMicroUSD int64
	}
	var mapping []struct {
		Action string
		Order  int
		Inputs []string
	}
	if json.Unmarshal(files["integrity/acceptance/"+name+".json"], &scenario) != nil ||
		json.Unmarshal(files["engineering/fixtures/"+name+"-inputs.json"], &mapping) != nil ||
		scenario.ProviderCalls != calls || scenario.UsedMicroUSD != cost || scenario.HeldMicroUSD != held ||
		len(mapping) != len(o.actions) || len(scenario.Schedule) != len(mapping) || len(mapping) == 0 {
		return "", rejected
	}
	var prior any
	var rows []object
	for i, step := range scenario.Schedule {
		if step.Action != o.actions[i] || mapping[i].Action != step.Action || mapping[i].Order != i+1 || step.Order != i+1 || len(mapping[i].Inputs) == 0 {
			return "", rejected
		}
		row := object{"subject": "research", "seq": i + 1, "at": step.At, "kind": o.outcomes[i], "previous": prior}
		rows = append(rows, row)
		prior = native.Digest(row)
	}
	if native.Digest(rows) != native.Digest(scenario.History) || strings.ToUpper(o.outcomes[len(rows)-1]) != scenario.State {
		return "", rejected
	}
	return prior.(string), nil
}
