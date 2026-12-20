// Package procurement owns the reference application's domain contracts.
package procurement

import "errors"

var Refused = errors.New("NOT_EXECUTED")

type Provider interface {
	Prepare(Intent) error
	Submit(Intent) (string, error)
	Lookup(Intent) (string, error)
	Invoice(Intent) (Invoice, error)
	CheckInventory(map[Intent]string) error
}

type Intent struct {
	Item                                                                  string
	Quantity                                                              int
	Key, Kind, Digest, Vendor, Amount, Currency, Destination, Invoice, PO string
}
type Invoice struct {
	ID, PO, Vendor, Amount, Currency, Item, Destination string
	Quantity                                            int
}

func (in Intent) Capability() string {
	return map[string]string{"order": "erp.order@1.0.0", "pay": "erp.pay@1.0.0", "cancel": "procurement.compensate@1.0.0", "release": "budget.release@1.0.0"}[in.Kind]
}
