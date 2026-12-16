// Package erp implements only the local simulated ERP. The provider owns an
// independent append-only ledger on a shared, durable POSIX filesystem.
package erp

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

type Fixture struct {
	Dir string
	// Fault injection for tests. These are never populated from requests.
	Drop, Refuse string
	AfterCommit  func()
}
type Intent struct {
	Item                                                                  string
	Quantity                                                              int
	Key, Kind, Digest, Vendor, Amount, Currency, Destination, Invoice, PO string
}
type Record struct {
	Intent  Intent
	Receipt string
	Invoice Invoice
}

var (
	Unknown    = errors.New("UNKNOWN_OUTCOME")
	Refused    = errors.New("NOT_EXECUTED")
	keyPattern = regexp.MustCompile("^[a-f0-9]{64}$")
)

func (f Fixture) Prepare(in Intent) error {
	if f.Dir == "" || !keyPattern.MatchString(in.Key) || !keyPattern.MatchString(in.Digest) || in.Currency != "TWD" || in.Amount == "" || in.Vendor == "" {
		return Unknown
	}
	switch in.Kind {
	case "order":
	case "pay":
		if in.Invoice == "" || in.Destination == "" || in.PO == "" {
			return Unknown
		}
	case "cancel":
		if in.PO == "" {
			return Unknown
		}
	default:
		return Unknown
	}
	return nil
}

func (f Fixture) path(in Intent) string { return filepath.Join(f.Dir, in.Kind+"-"+in.Key) }

// Publish a fully synced record with create-if-absent semantics. Concurrent
// senders of the same key observe the same receipt or a digest conflict.
func (f Fixture) Submit(in Intent) (string, error) {
	if err := f.Prepare(in); err != nil {
		return "", err
	}
	if f.Refuse == in.Kind {
		return "", Refused
	}
	file, err := os.CreateTemp(f.Dir, ".pending-")
	if err != nil {
		return "", Unknown
	}
	defer os.Remove(file.Name())
	record := Record{Intent: in, Receipt: in.Kind + "-" + rand.Text()}
	if in.Kind == "order" {
		record.Invoice = Invoice{"invoice-" + record.Receipt, record.Receipt, in.Vendor, in.Amount, in.Currency, in.Item, in.Destination, in.Quantity}
	}
	err = json.NewEncoder(file).Encode(record)
	if err == nil {
		err = file.Sync()
	}
	if e := file.Close(); err != nil || e != nil {
		return "", Unknown
	}
	if err = os.Link(file.Name(), f.path(in)); err != nil && !errors.Is(err, os.ErrExist) {
		return "", Unknown
	}
	receipt, err := f.Lookup(in)
	if err != nil {
		return "", err
	}
	if f.AfterCommit != nil {
		f.AfterCommit()
	}
	if f.Drop == in.Kind {
		return "", Unknown
	}
	return receipt, nil
}
func (f Fixture) Lookup(in Intent) (string, error) {
	if err := f.Prepare(in); err != nil {
		return "", err
	}
	dir, err := os.Open(f.Dir)
	if err != nil {
		return "", Unknown
	}
	defer dir.Close()
	raw, err := os.ReadFile(f.path(in))
	var record Record
	if err != nil || dir.Sync() != nil || json.Unmarshal(raw, &record) != nil || record.Intent != in || record.Receipt == "" {
		return "", Unknown
	}
	return record.Receipt, nil
}
func (f Fixture) Count(kind string) (int, error) {
	files, err := os.ReadDir(f.Dir)
	n := 0
	for _, file := range files {
		if strings.HasPrefix(file.Name(), kind+"-") {
			n++
		}
	}
	return n, err
}

type Invoice struct {
	ID, PO, Vendor, Amount, Currency, Item, Destination string
	Quantity                                            int
}

func (f Fixture) Invoice(order Intent) (Invoice, error) {
	if order.Kind != "order" || f.Prepare(order) != nil {
		return Invoice{}, Unknown
	}
	raw, err := os.ReadFile(f.path(order))
	var record Record
	if err != nil || json.Unmarshal(raw, &record) != nil || record.Intent != order || record.Receipt == "" || record.Invoice.PO != record.Receipt {
		return Invoice{}, Unknown
	}
	return record.Invoice, nil
}

// CheckInventory compares a dedicated, offline fixture ledger with confirmed
// effects in both directions. Unknown files or keys fail closed. Never expose
// another namespace's receipts through the comparison.
func (f Fixture) CheckInventory(expected map[Intent]string) error {
	entries, err := os.ReadDir(f.Dir)
	if err != nil {
		return Unknown
	}
	if len(entries) != len(expected) {
		return Unknown
	}
	for _, entry := range entries {
		if !entry.Type().IsRegular() {
			return Unknown
		}
	}
	for in, want := range expected {
		got, err := f.Lookup(in)
		if err != nil || want != got {
			return Unknown
		}
	}
	return nil
}
