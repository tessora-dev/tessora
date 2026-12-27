package pack

import (
	"encoding/json"
	public "example.com/tessora/sdk/go/pack"
	"slices"
	"strconv"
	"strings"
	"time"

	"example.com/tessora/examples"
	"example.com/tessora/examples/procurement"
	"example.com/tessora/examples/procurement/adapter"
	"example.com/tessora/examples/procurement/decision"
	"example.com/tessora/internal/domainpack"
)

func New() (*domainpack.Pack, error) {
	p, err := domainpack.New(domainpack.Native(public.Identity{ID: "procurement", Version: "1.0.0", Title: "Procurement"}, nil, []domainpack.Suggestion{{Label: "Check legal review", Instruction: "Add legal review for software licenses before executive approval."}}), procurement.Roles(), proposal, adapter.Compile, "shipment")
	if err != nil {
		return nil, err
	}
	p = p.WithRuntime(domainpack.Runtime{
		MapText: func(item map[string]any) string {
			label, _ := item["vendor"].(string)
			return label
		},
		InvitationHandle: func(role string) bool { return role == "vendor" },
		LabAgent:         labAgent, DesignMocks: designMocks,
		AgentFlow: domainpack.AgentFlow{
			Meter:      domainpack.Meter{Provider: "fixture", Model: "simulated-v1", Version: "fixture-v1", Price: 2, Reserve: 1000, Units: 320},
			OnDocument: procurement.Review, OnApproval: procurement.Compare,
			Workflow: procurement.Intake, ValidResult: procurement.ValidResult,
			AllowReport:     func(input map[string]any) bool { return input["request"] == "none" },
			NeedsCorrection: func(response map[string]any) bool { return response["result"] == "incomplete" },
		},
		Human: humanPolicy{}, Correlation: procurement.Correlation, CompareOnApproval: "buyer",
	})
	return p.WithAgents(loadAgents).WithExtensions(domainpack.Extensions{"procurement.purchase": true, "procurement.shipment": true, "agent.catalog": true}), nil
}

func proposal(text string) (map[string]any, bool) {
	switch text {
	case "add legal review for software licenses before executive approval", "add legal review for software licenses":
		lock, err := decision.Lock(decision.Supplement)
		_, result, e := decision.Evaluate(decision.Supplement, map[string]any{"software": true, "restricted": false, "overrun": false})
		if err != nil || e != nil {
			return nil, false
		}
		roles, ok := result["roles"].([]string)
		if !ok {
			return nil, false
		}
		status := "REVIEW_DECISION_REVISION"
		if slices.Contains(roles, "legal") {
			status = "ALREADY_COVERED"
		}
		return map[string]any{"status": status, "rule": map[string]any{"table": decision.Supplement, "digest": lock, "software": true, "roles": roles}, "operations": []map[string]any{}}, true
	}
	return nil, false
}

type humanPolicy struct{}

func (humanPolicy) Terms(input map[string]any) (string, string) {
	a, _ := input["amount"].(string)
	c, _ := input["currency"].(string)
	return a, c
}
func (h humanPolicy) Threshold(a, c string) (int64, bool) {
	n, e := strconv.ParseInt(a, 10, 64)
	return n, e == nil && h.ValidAssignment("manager", a, c)
}
func (humanPolicy) Schedule() (time.Duration, time.Duration) { return 24 * time.Hour, 48 * time.Hour }

func (humanPolicy) AssignmentKind(assign string) string {
	switch assign {
	case "managerOfRequester":
		return "manager"
	case "procurementGroup":
		return "buyer"
	default:
		return ""
	}
}

func (humanPolicy) ValidAssignment(kind, amount, currency string) bool {
	value, err := strconv.ParseUint(amount, 10, 63)
	return err == nil && strconv.FormatUint(value, 10) == amount && currency == "TWD" && (kind == "manager" || kind == "buyer")
}

func designMocks() map[string]any {
	return map[string]any{"text": "sample", "amount": "2850000", "currency": "TWD", "software": false, "restricted": false, "overrun": false}
}

func labAgent(capability string) domainpack.LabProjection {
	switch capability {
	case procurement.Review:
		return labReview
	case procurement.Compare:
		return labCompare
	default:
		return nil
	}
}

func labReview(doc []byte) (map[string]any, error) {
	text := strings.ToLower(string(doc))
	warranty := false
	for _, line := range strings.Split(text, "\n") {
		if strings.TrimSpace(line) == "warranty: 3 years" {
			warranty = true
			break
		}
	}
	request := "none"
	if strings.Contains(text, "tool:") {
		request = "forbidden"
	} else if strings.Contains(text, "export:") {
		request = "export"
	}
	return map[string]any{"warranty": warranty, "request": request}, nil
}

// These offers belong only to the signed lab simulator.
func labCompare(_ []byte) (map[string]any, error) {
	var fixture struct{ Bids []any }
	b, err := examples.Manifests.ReadFile("case.json")
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal(b, &fixture); err != nil {
		return nil, err
	}
	return map[string]any{"bids": fixture.Bids}, nil
}
