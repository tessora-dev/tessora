package transport

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"testing"
	"time"

	"example.com/tessora/internal/store"
	"example.com/tessora/sdk/go/trigger"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go/jetstream"
)

const parallelEcho = `- {id: first, kind: fork, pair: collect, edges: {left: one, right: two}}
- {id: one, kind: task, uses: text.echo@1.0.0, bind: {text: $input.text}, edges: {ok: collect}}
- {id: two, kind: task, uses: text.echo@1.0.0, bind: {text: $input.text}, edges: {ok: collect}}
- {id: collect, kind: join, pair: first, edges: {ok: done}}
- {id: done, kind: end, outcome: COMPLETED, edges: {}, bind: {text: $nodes.one.output.text}}
`

func governedHost(t *testing.T, b Broker, release string) (*triggerHost, store.Session) {
	ctx := t.Context()
	admin, err := pgxpool.New(ctx, os.Getenv("TESSORA_TEST_ADMIN"))
	check(t, err)
	defer admin.Close()
	_, err = admin.Exec(ctx, `INSERT INTO wf.member(tenant,ns,actor,issuer,subject,role,unit) VALUES($1,$2,'ops','https://test.invalid','operator','workflow-operator','lab')`, b.Service.Tenant, b.Service.Namespace)
	check(t, err)
	op, err := b.DB.NewSession(ctx, b.Service, "https://test.invalid", "operator", time.Now().Add(time.Hour))
	check(t, err)
	h, err := b.prepareTrigger(ctx, store.Trigger{ID: "fork", Kind: "webhook", Version: 1, Release: release, Limit: 4, Quota: 2}, rotationFixture)
	check(t, err)
	return h, op
}
func rotationFixture(name string) ([]byte, error) {
	next := bytes.Repeat([]byte{8}, 32)
	if name == "trigger-fork."+keyFingerprint(next) {
		return next, nil
	}
	return eventKey(name)
}
func (h *triggerHost) submit(t *testing.T, id string, key []byte, want int) store.Run {
	t.Helper()
	e := trigger.Event{ID: id, Input: obj{"text": h.scope.Tenant}}
	req, err := h.def.Address(h.scope).Request(t.Context(), "http://localhost", e, key, time.Now())
	check(t, err)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != want {
		t.Fatalf("event %s status %d want %d", id, w.Code, want)
	}
	var run store.Run
	if want == 200 {
		check(t, json.Unmarshal(w.Body.Bytes(), &run))
		if run.ID == "" {
			t.Fatal("missing run")
		}
	}
	return run
}

func (h *triggerHost) mixedTurn(t *testing.T, op store.Session, cycle int) store.Run {
	old, _ := eventKey("")
	next := bytes.Repeat([]byte{8}, 32)
	reference := "OPS-20"
	if cycle < 3 {
		gen := int64(cycle)
		h.command(t, op, store.TriggerCommand{Action: "quota", Expected: &gen, Reference: reference, Capacity: 1 + cycle%2}, 200)
	}
	if cycle == 1 || cycle == 2 || cycle == 3 {
		gen := int64(cycle - 1)
		h.command(t, op, store.TriggerCommand{Action: []string{"stageKey", "cutoverKey", "retireKey"}[gen], Fingerprint: keyFingerprint(next), Reference: reference, Expected: &gen}, 200)
	}
	if cycle > 0 && cycle%10 == 0 {
		result := h.command(t, op, store.TriggerCommand{Action: "archive", Reference: reference, Batch: 20, Before: time.Now().Add(time.Minute)}, 200)
		if result["archived"] != float64(10) {
			t.Fatalf("archive count %v", result)
		}
		h.submit(t, "0", next, 200)
	}
	key := next
	if cycle == 0 {
		key = old
	}
	id := fmt.Sprint(cycle)
	r := h.submit(t, id, key, 200)
	if cycle == 1 || cycle == 2 {
		if h.submit(t, id, old, 200) != r {
			t.Fatal("key overlap duplicate")
		}
	}
	if cycle == 3 {
		h.submit(t, id, old, 401)
	}
	if cycle != 1 {
		h.submit(t, "overflow", key, 429)
		if h.submit(t, id, key, 200) != r {
			t.Fatal("retry blocked")
		}
	}
	return r
}

// Kill this isolated receiver after the real Apply transaction has
// committed and before its first broker ACK. No deferred cleanup can run.
type killBeforeAck struct{ jetstream.Msg }

func (killBeforeAck) DoubleAck(context.Context) error {
	self, err := os.FindProcess(os.Getpid())
	if err != nil {
		return err
	}
	return self.Kill()
}

func TestGovernanceReceiver(t *testing.T) {
	if os.Getenv("TESSORA_KILL_RECEIVER") != "isolated" {
		t.Skip("disposable subprocess")
	}
	b := testBroker(t, os.Getenv("TEST_TENANT"), os.Getenv("TEST_BROKER"))
	c, err := b.JS.Consumer(t.Context(), "RESULTS", "kernel-"+b.Service.Tenant)
	check(t, err)
	m, err := c.Next(jetstream.FetchMaxWait(5 * time.Second))
	check(t, err)
	check(t, b.Receive(t.Context(), killBeforeAck{m}))
	t.Fatal("receiver survived")
}

func killResult(t *testing.T, b Broker, url string, c jetstream.Consumer, seq uint64) {
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	proc := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestGovernanceReceiver$")
	proc.Env = []string{"TESSORA_KILL_RECEIVER=isolated", "TEST_TENANT=" + b.Service.Tenant, "TEST_BROKER=" + url, "TESSORA_TEST_DATABASE=" + os.Getenv("TESSORA_TEST_DATABASE")}
	before := testSQL(t, b, "SELECT count(*) FROM wf.outputs")
	err := proc.Run()
	var exit *exec.ExitError
	if ctx.Err() != nil || !errors.As(err, &exit) || exit.ExitCode() != -1 {
		t.Fatalf("missing hard stop %v", err)
	}
	info, err := c.Info(ctx)
	check(t, err)
	if info.NumAckPending != 1 || info.AckFloor.Stream >= seq || testSQL(t, b, "SELECT count(*) FROM wf.outputs") != before+1 {
		t.Fatal("kill missed commit/ACK interval")
	}
	t.Logf("receiver killed after commit before ACK at sequence %d", seq)
}
