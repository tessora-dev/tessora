package transport

import (
	"crypto/rand"
	"os"
	"strings"
	"testing"

	"example.com/tessora/internal/store"
)

// The first tenant is fenced after startup. Only the other tenant may
// progress, even though both namespaces and application inputs are identical.
func TestRecoveryTenantIsolation(t *testing.T) {
	if os.Getenv("TESSORA_TEST_DATABASE") == "" {
		t.Skip("requires tests/integration.sh")
	}
	ctx := t.Context()
	url := localNATS(t)
	var lanes []Broker
	for range 2 {
		b := testBroker(t, strings.ToLower(rand.Text()), url)
		_, e := b.Setup(ctx)
		check(t, e)
		l := lab{t: t, scope: b.Service, db: b.DB}
		l.startFlow(undoChild, obj{"text": "one"})
		lanes = append(lanes, b)
	}
	blocked, ok := lanes[0], lanes[1]
	s, e := NewTenantScheduler(lanes)
	check(t, e)
	admin := blocked.Service
	admin.Role = "recovery"
	check(t, blocked.DB.Fence(ctx, admin, rand.Text()))
	turns := s.Round(ctx)
	if len(turns) != 2 || turns[0].Err == nil || turns[0].Delivery.ID != "" || turns[1].Err != nil || turns[1].Delivery.ID == "" {
		t.Fatal("a failed tenant suppressed or borrowed a peer turn")
	}
	for i, b := range lanes {
		c, e := b.JS.Consumer(ctx, "WORK", "work-"+b.Service.Tenant+"-echo")
		check(t, e)
		info, e := c.Info(ctx)
		check(t, e)
		if int(info.NumPending) != i || testSQL(t, b, "SELECT count(*) FROM wf.outbox WHERE published_at IS NOT NULL") != i {
			t.Fatal("unexpected tenant delivery", i)
		}
	}
	bad := ok
	bad.Service = store.Principal{Tenant: "*", Namespace: "lab", Actor: "kernel"}
	if _, e := NewTenantScheduler([]Broker{bad}); e == nil {
		t.Fatal("invalid scope")
	}

}
