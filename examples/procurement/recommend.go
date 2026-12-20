package procurement

import (
	"encoding/json"
	"errors"
	"strconv"

	"example.com/tessora/examples"
	"example.com/tessora/examples/procurement/decision"
)

var InvalidOffer = errors.New("invalid offer")
var OverEstimate = errors.New("over estimate")

// Recommend resolves the sealed offer. The caller retains the case lock and
// checks the current document and human authority before committing anything.
func (e *Evidence[D]) Recommend(vendor, reason string) (any, error) {
	var fixture struct {
		Currency, Estimate string
		Bids               []struct {
			Vendor    string `json:"vendor"`
			Amount    string `json:"amount"`
			Compliant bool   `json:"compliant"`
		}
	}
	raw, err := examples.Manifests.ReadFile("case.json")
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal(raw, &fixture); err != nil {
		return nil, err
	}
	e.Vendor, e.Item, e.Quantity, e.Currency = vendor, "server", 3, fixture.Currency
	e.Rationale, e.Destination, e.Installment = reason, "fixture-account-"+vendor, "1"
	e.Amount = ""
	for _, bid := range fixture.Bids {
		if bid.Vendor == vendor && bid.Compliant {
			e.Amount = bid.Amount
		}
	}
	_, out, err := decision.Evaluate(decision.Award, Object{"amount": e.Amount, "currency": e.Currency})
	if err != nil {
		return nil, InvalidOffer
	}
	e.Role = out["role"].(string)
	e.Policy, err = decision.Lock(decision.Award)
	if err != nil {
		return nil, err
	}
	amount, err := strconv.ParseInt(e.Amount, 10, 64)
	if err != nil {
		return nil, InvalidOffer
	}
	estimate, err := strconv.ParseInt(fixture.Estimate, 10, 64)
	if err != nil || amount > estimate {
		return nil, OverEstimate
	}
	return fixture.Bids, nil
}
