package transport

import (
	"crypto/rand"
	"errors"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"example.com/tessora/examples/packs"
	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/store"
)

func TestInvalidStreamReplication(t *testing.T) {
	for _, n := range []int{-1, 2, 4} {
		if _, err := (Broker{StreamReplicas: n}).SetupHost(t.Context()); err == nil {
			t.Fatal("accepted invalid replica count", n)
		}
	}
}

func TestManagedBrokerStartup(t *testing.T) {
	if os.Getenv("TESSORA_TEST_DATABASE") == "" {
		t.Skip("requires ephemeral PostgreSQL and JetStream")
	}
	ctx := t.Context()
	b := testBroker(t, strings.ToLower(rand.Text()), localNATS(t))
	var err error
	b.DB.PackCatalog, err = packs.Catalog()
	check(t, err)
	b.DB.Pack, err = b.DB.PackCatalog.Load("maintenance@1.0.0")
	check(t, err)
	// A worker may still hit a stale API during a rolling upgrade.
	claim := func(b Broker, want int) {
		h := Handler(b.DB, map[string]store.Principal{"test-session": b.Workers["echo"]})
		r := httptest.NewRequest("POST", "/v1/namespaces/lab/tasks/work/claim", strings.NewReader(`{"dispatchId":"dispatch"}`))
		r.Header.Set("Authorization", "Bearer test-session")
		r.Header.Set("Idempotency-Key", "test-key")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Errorf("claim status %d want %d: %s", w.Code, want, w.Body.String())
		}
	}
	claim(b, 503)
	c, err := b.SetupHost(ctx)
	check(t, err)
	check(t, b.DB.CheckPack(ctx, b.Service))
	_, err = b.SetupHost(ctx)
	check(t, err)
	if testSQL(t, b, "SELECT count(*) FROM wf.pack_event") != 1 {
		t.Fatal("duplicate adoption")
	}
	mismatch := b
	mismatch.StreamReplicas = 3
	if _, err := mismatch.SetupHost(ctx); err == nil {
		t.Fatal("changed live stream replication")
	}
	stream, err := b.JS.Stream(ctx, "RESULTS")
	check(t, err)
	if stream.CachedInfo().Config.Replicas != 1 {
		t.Fatal("replication drift")
	}
	other := b
	other.DB.Pack, err = b.DB.PackCatalog.Load("maintenance@1.1.0")
	check(t, err)
	_, err = other.SetupHost(ctx)
	if !errors.Is(err, kernel.ErrConflict) {
		t.Fatal("unstaged reader admitted", err)
	}
	claim(other, 503)
	if _, err = other.NextResult(ctx, c); !errors.Is(err, kernel.ErrConflict) {
		t.Fatal("fenced reader pulled", err)
	}
	check(t, b.DB.CheckPack(ctx, b.Service))
}
