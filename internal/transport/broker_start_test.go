package transport

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"example.com/tessora/examples/packs"
	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/store"
	"github.com/nats-io/nats.go/jetstream"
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

// Force just the startup API errors. The HA drill exercises real R3 placement.
type placementErrors struct {
	jetstream.JetStream
	calls int
}

func (p *placementErrors) CreateStream(context.Context, jetstream.StreamConfig) (jetstream.Stream, error) {
	p.calls++
	if p.calls == 1 {
		return nil, &jetstream.APIError{Code: 400, ErrorCode: 10005}
	}
	return nil, jetstream.ErrStreamNameAlreadyInUse
}

func TestPlacementRetry(t *testing.T) {
	for _, tc := range []struct {
		replicas, want int
		cancel         bool
	}{{1, 1, false}, {3, 2, false}, {3, 1, true}} {
		js := new(placementErrors)
		ctx, cancel := context.WithCancel(t.Context())
		if tc.cancel {
			cancel()
		}
		err := (Broker{JS: js}).createStream(ctx, jetstream.StreamConfig{Replicas: tc.replicas})
		cancel()
		if err == nil || js.calls != tc.want || errors.Is(err, context.Canceled) != tc.cancel || errors.Is(err, jetstream.ErrStreamNameAlreadyInUse) != (tc.want == 2) {
			t.Fatalf("%+v calls=%d err=%v", tc, js.calls, err)
		}
	}
}

func TestQuorumRequiresCurrentFollower(t *testing.T) {
	c := &jetstream.ClusterInfo{Leader: "js1", Replicas: []*jetstream.PeerInfo{{Name: "js2", Offline: true, Current: true}, {Name: "js3"}}}
	if quorum(nil) || quorum(c) {
		t.Fatal("minority ready")
	}
	c.Replicas[1].Current = true
	if !quorum(c) {
		t.Fatal("majority unavailable")
	}
	c.Leader = ""
	if quorum(c) {
		t.Fatal("no leader")
	}
	c.Leader = "js3"
	if quorum(c) {
		t.Fatal("counted leader twice")
	}
	c.Leader = "js1"
	c.Replicas = c.Replicas[1:]
	if quorum(c) {
		t.Fatal("wrong replication")
	}
}
