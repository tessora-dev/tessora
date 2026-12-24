package storage_test

import (
	"crypto/rand"
	"errors"
	"example.com/tessora/examples/erp"
	"example.com/tessora/examples/packs"
	"example.com/tessora/examples/procurement/storage"
	"example.com/tessora/internal/store"
	"testing"
)

func TestEffectApplicationIsolation(t *testing.T) {
	for _, name := range []string{"", "maintenance", "procurement"} {
		p, err := packs.Load(name)
		if err != nil {
			t.Fatal(err)
		}
		adapter := storage.Adapter{Provider: &erp.Fixture{Dir: t.TempDir()}}
		db := store.Store{Pack: p, Application: adapter, ID: rand.Text}
		principal := store.Principal{Tenant: "acme", Namespace: "lab", Actor: "controller"}
		if name == "procurement" {
			db.Application = storage.Adapter{}
		}
		// No pool is supplied. Rejection must precede any storage or provider I/O.
		if e := db.ProcessEffect(t.Context(), principal); !errors.Is(e, store.ErrDenied) {
			t.Fatalf("%q: %v", name, e)
		}
	}
}
