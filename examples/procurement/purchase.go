package procurement

type Command struct {
	Action, Vendor, Digest, Reason, SealedDigest string
	Revision                                     int64
}

// The local ERP supports one complete three-server shipment and installment.
// Submitted vendor IDs select immutable offers. No command supplies a price,
// beneficiary, destination, receipt or policy outcome.
type Evidence[D any] struct {
	Agent                                                                *AgentEvidence `json:",omitempty"`
	Case, Owner, Unit, Buyer, ManagerDecision, BuyerDecision             string
	Document                                                             D
	AwardRevision                                                        int64
	Vendor, Amount, Currency, Destination, Item, Policy, Role, Rationale string
	Quantity                                                             int
	PO, Shipment, Invoice, Installment                                   string
}
type Approval struct {
	Actor, Digest, Mandate string
	Revision, Policy       int64
}
type Purchase[D any] struct {
	PaymentRevision                             int64
	Revision                                    int64
	State, Budget, Operation, Incident, Receipt string
	Evidence                                    Evidence[D]
	Award, Payment                              Approval
	RequesterAccepted, ITAccepted               string
}

func (e Evidence[D]) Matches(invoice Invoice) bool {
	return invoice.ID != "" && (e.Invoice == "" || e.Invoice == invoice.ID) && invoice.PO == e.PO && invoice.Vendor == e.Vendor && invoice.Amount == e.Amount && invoice.Currency == e.Currency && invoice.Item == e.Item && invoice.Quantity == e.Quantity && invoice.Destination == e.Destination
}
