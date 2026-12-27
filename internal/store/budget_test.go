package store

import (
	"crypto/rand"
	"example.com/tessora/internal/domainpack"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var testMeter = domainpack.Meter{Provider: "fixture", Model: "simulated-v1", Version: "fixture-v1", Price: 2, Reserve: 1000, Units: 320}

func TestT26(t *testing.T) {
	if os.Getenv("TESSORA_TEST_DATABASE") == "" {
		t.Skip("requires tests/integration.sh")
	}
	ctx := t.Context()
	pool, err := pgxpool.New(ctx, os.Getenv("TESSORA_TEST_DATABASE"))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	db := Store{Pool: pool, ID: rand.Text}
	p := Principal{Tenant: "acme", Namespace: rand.Text(), Actor: "scheduler"}
	run := func(root, id string, n int64, charge string) error {
		return db.scoped(ctx, p, func(tx pgx.Tx) error {
			if charge != "" {
				return settleUsage(ctx, tx, p, id, charge, n, testMeter)
			}
			return reserveUsage(ctx, tx, p, root, id, n, testMeter)
		})
	}
	for id, n := range map[string]int64{"a": 4000, "b": 5000} {
		if err = run("root", id, n, ""); err != nil {
			t.Fatal(err)
		}
	}
	if err = run("root", "c", 3000, ""); err != ErrBudget {
		t.Fatal(err)
	}
	for range 2 {
		if err = run("root", "b", 3200, "charge"); err != nil {
			t.Fatal(err)
		}
	}
	if err = run("root", "b", 3100, "charge"); err == nil {
		t.Fatal("changed settlement")
	}
	if err = db.scoped(ctx, p, func(tx pgx.Tx) error {
		var remaining, charges, cost int
		err := tx.QueryRow(ctx, `SELECT token_limit-held-spent,(SELECT count(*) FROM wf.usage),micro_limit-micro_held-micro_spent FROM wf.budgets WHERE id='case:root'`).Scan(&remaining, &charges, &cost)
		if err == nil && (remaining != 2800 || charges != 1 || cost != 5600) {
			t.Errorf("remaining %d charges %d cost %d", remaining, charges, cost)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestBudgetRace(t *testing.T) {
	if os.Getenv("TESSORA_TEST_DATABASE") == "" {
		t.Skip("requires tests/integration.sh")
	}
	ctx := t.Context()
	pool, err := pgxpool.New(ctx, os.Getenv("TESSORA_TEST_DATABASE"))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	db := Store{Pool: pool, ID: rand.Text}
	p := Principal{Tenant: "acme", Namespace: rand.Text(), Actor: "scheduler"}
	reserve := func(root, call string, n int64) error {
		return db.scoped(ctx, p, func(tx pgx.Tx) error { return reserveUsage(ctx, tx, p, root, call, n, testMeter) })
	}
	// Ten independent roots share the same namespace ceiling.
	for range 9 {
		if err = reserve(rand.Text(), rand.Text(), 10000); err != nil {
			t.Fatal(err)
		}
	}
	done := make(chan error, 2)
	for range 2 {
		go func() { done <- reserve(rand.Text(), rand.Text(), 6000) }()
	}
	first, second := <-done, <-done
	if !(first == nil && second == ErrBudget || second == nil && first == ErrBudget) {
		t.Fatal(first, second)
	}
}

func TestMeterIdentity(t *testing.T) {
	changed := testMeter
	changed.Price++
	if testMeter.RateID() != "fixture-v1" || changed.RateID() == testMeter.RateID() {
		t.Fatal("meter drift")
	}
	next := changed
	next.Model = "new"
	if next.RateID() == changed.RateID() {
		t.Fatal("model drift")
	}
}
