package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"example.com/tessora/internal/bpm"
	"example.com/tessora/internal/compiler"
	"example.com/tessora/internal/store"
	"example.com/tessora/internal/transport"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestTriggerProfile(t *testing.T) {
	m := http.NewServeMux()
	if mountTriggers(t.Context(), transport.Broker{}, m, "") != nil {
		t.Fatal("off by default")
	}
	file := filepath.Join(t.TempDir(), "profile")
	for _, raw := range []string{"[]", "null", "[] []", `[{"tenant":"untrusted"}]`, `[{"id":"x","id":"y"}]`, `[{"kind":"custom","id":"../../x"}]`} {
		if err := os.WriteFile(file, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		if mountTriggers(t.Context(), transport.Broker{}, m, file) == nil {
			t.Fatal("invalid profile accepted")
		}
	}
}
func TestTriggerServerLoop(t *testing.T) {
	dsn := os.Getenv("TESSORA_TEST_DATABASE")
	if dsn == "" {
		t.Skip("requires PostgreSQL")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	b := transport.Broker{DB: bpm.Install(store.Store{Pool: pool, ID: rand.Text}), Service: store.Principal{Tenant: strings.ToLower(rand.Text()), Namespace: "lab", Actor: "scheduler"}}
	src, err := os.ReadFile("../../examples/fork.yaml")
	if err != nil {
		t.Fatal(err)
	}
	plan, err := compiler.Compile(src)
	if err != nil {
		t.Fatal(err)
	}
	r, err := b.DB.Publish(ctx, b.Service, rand.Text(), src, plan.LockDigest())
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "profile")
	d := store.Trigger{ID: "clock", Kind: "interval", Limit: 1, Release: r.ID, From: time.Now().UTC().Truncate(time.Second).Add(-time.Minute), Seconds: 60, Batch: 2, Input: store.Object{"text": "test"}}
	raw, err := json.Marshal([]store.Trigger{d})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(file, raw, 0600); err != nil {
		t.Fatal(err)
	}
	scheduler, stop := context.WithCancel(ctx)
	defer stop()
	for range 2 {
		if err = mountTriggers(scheduler, b, http.NewServeMux(), file); err != nil {
			t.Fatal(err)
		}
	}
	admin, err := pgxpool.New(ctx, os.Getenv("TESSORA_TEST_ADMIN"))
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	var n int
	for n == 0 {
		if err = admin.QueryRow(ctx, "SELECT count(*) FROM wf.trigger_firing WHERE tenant=$1", b.Service.Tenant).Scan(&n); err != nil {
			t.Fatal(err)
		}
		time.Sleep(25 * time.Millisecond)
	}
	if n != 1 {
		t.Fatal(n)
	}
	if _, err = admin.Exec(ctx, "UPDATE wf.trigger_cursor SET enabled=false WHERE tenant=$1 AND ns='lab' AND id='clock'", b.Service.Tenant); err != nil {
		t.Fatal(err)
	}
	var run string
	if err = admin.QueryRow(ctx, "SELECT run_id FROM wf.trigger_firing WHERE tenant=$1", b.Service.Tenant).Scan(&run); err != nil {
		t.Fatal(err)
	}
	if _, err = b.DB.Action(ctx, b.Service, rand.Text(), run, "cancel", "stop", 1); err != nil {
		t.Fatal(err)
	}
	if err = mountTriggers(scheduler, b, http.NewServeMux(), file); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1200 * time.Millisecond)
	if err = admin.QueryRow(ctx, "SELECT count(*) FROM wf.trigger_firing WHERE tenant=$1", b.Service.Tenant).Scan(&n); err != nil || n != 1 {
		t.Fatal("disabled cursor started", n, err)
	}
}

// An outside system that answers a wait has its own session and its own
// credential, and shares neither with a user, a worker or another system.
func TestReplySessions(t *testing.T) {
	files := map[string]string{"reply-ticket-system": "one", "reply-auditor": "two", "reply-copy": "one", "reply-user": "taken", "reply-none": ""}
	read := func(name string) string { return files[name] }
	taken := map[string]store.Principal{"taken": {Tenant: "acme", Namespace: "lab", Actor: "lab-user"}}
	got, err := replySessions("ticket-system,auditor", taken, read)
	if err != nil || len(got) != 2 || got["one"].Role != "ticket-system" || got["one"].Actor != "reply-ticket-system" || got["one"].Pool != "" || !got["two"].Valid() {
		t.Fatal(got, err)
	}
	if none, err := replySessions("", taken, read); err != nil || len(none) != 0 {
		t.Fatal(none, err)
	}
	for _, roles := range []string{"Ticket", "ticket-system,", "ticket-system,copy", "user", "none", "ticket-system,ticket-system", "a b"} {
		if _, err := replySessions(roles, taken, read); err == nil {
			t.Fatal("accepted " + roles)
		}
	}
}
