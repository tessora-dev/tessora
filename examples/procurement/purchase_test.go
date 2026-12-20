package procurement

import "testing"

func TestOfferAndInvoiceBinding(t *testing.T) {
	var e Evidence[string]
	for _, vendor := range []string{"B", "unknown"} {
		if _, err := e.Recommend(vendor, "test"); err != InvalidOffer {
			t.Fatalf("%s was eligible: %v", vendor, err)
		}
	}
	if _, err := e.Recommend("A", "test"); err != nil || e.Amount != "2850000" || e.Destination != "fixture-account-A" || e.Policy == "" {
		t.Fatal("offer drift", err)
	}
	e.Invoice, e.PO = "inv", "order"
	original := Invoice{ID: e.Invoice, PO: e.PO, Vendor: e.Vendor, Amount: e.Amount, Currency: e.Currency, Item: e.Item, Quantity: e.Quantity, Destination: e.Destination}
	if !e.Matches(original) {
		t.Fatal("matching invoice rejected")
	}
	for name, change := range map[string]func(*Invoice){
		"id":          func(i *Invoice) { i.ID = "different" },
		"order":       func(i *Invoice) { i.PO = "different" },
		"vendor":      func(i *Invoice) { i.Vendor = "other" },
		"amount":      func(i *Invoice) { i.Amount = "1" },
		"currency":    func(i *Invoice) { i.Currency = "USD" },
		"item":        func(i *Invoice) { i.Item = "other" },
		"quantity":    func(i *Invoice) { i.Quantity++ },
		"destination": func(i *Invoice) { i.Destination = "other" },
	} {
		changed := original
		change(&changed)
		if e.Matches(changed) {
			t.Errorf("accepted changed %s", name)
		}
	}
}

func TestComparisonIsAdvisory(t *testing.T) {
	input := Object{"bids": []any{Object{"vendor": "A", "compliant": true, "amount": "50"}, Object{"vendor": "B", "compliant": false, "amount": "10"}}}
	if !ValidResult(Compare, input, Object{"result": "A"}) || ValidResult(Compare, input, Object{"result": "B"}) || ValidResult("unknown", input, Object{"result": "A"}) {
		t.Fatal("comparison eligibility")
	}
}
