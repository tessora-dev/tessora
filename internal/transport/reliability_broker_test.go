package transport

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats.go/jetstream"

	procurementpack "example.com/tessora/examples/procurement/pack"
	"example.com/tessora/internal/store"
)

// Stop at the real Receive boundary. No ACK or NAK is sent.
type exitAtAck struct{ jetstream.Msg }

func (exitAtAck) DoubleAck(context.Context) error { os.Exit(76); return nil }

func TestReliabilityCrashConsumer(t *testing.T) {
	url := os.Getenv("TEST_REPLAY_BROKER")
	if url == "" {
		t.Skip("subprocess only")
	}
	b := testBroker(t, "acme", url)
	pack, e := procurementpack.New()
	check(t, e)
	b.DB.Pack = pack
	if os.Getenv("TEST_SEGMENT_RESULT") == "1" {
		b.DB.WorkflowRecovery = true
		b.DB.ContinueAfter = 4
	}
	b.Workers["echo"] = store.Principal{Tenant: "acme", Namespace: os.Getenv("TEST_RESTART_NS"), Actor: "worker", Pool: "echo"}
	c, e := b.JS.Consumer(t.Context(), "RESULTS", "kernel-acme")
	check(t, e)
	m, e := c.Next(jetstream.FetchMaxWait(5 * time.Second))
	check(t, e)
	check(t, b.Receive(t.Context(), exitAtAck{m}))
	t.Fatal("consumer acknowledged or rejected message before crash point")
}

func TestReliabilityReplay(t *testing.T) {
	l := evidenceLab(t)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	url := localNATS(t)
	b := testBroker(t, "acme", url)
	b.Service = l.scope
	b.DB.Pack = l.db.Pack
	c, e := b.Setup(ctx)
	check(t, e)
	ci, e := c.Info(ctx)
	check(t, e)
	cfg := ci.Config
	cfg.AckWait = time.Second
	c, e = b.JS.UpdateConsumer(ctx, "RESULTS", cfg)
	check(t, e)
	in := l.caseInput()
	run := l.startFlow(strings.Replace(parallelReview, "quorum:2", "all", 1), in)
	path := l.path(run.ID)
	body, e := json.Marshal(decision(l.call("john", path, nil, 200)))
	check(t, e)
	p, f := l.claimEcho("")
	b.Workers["echo"] = p
	id := rand.Text()
	data, e := json.Marshal(obj{"id": id, "kind": "result", "version": 1, "tenant": p.Tenant, "namespace": p.Namespace, "pool": p.Pool, "executionId": f.Run, "taskId": f.Task, "dispatchId": f.Dispatch, "attemptId": f.Attempt, "epoch": f.Epoch, "status": "success", "payload": obj{"text": "hello"}})
	check(t, e)
	pub, e := b.JS.Publish(ctx, "evt.v1.acme.echo.result", data, jetstream.WithMsgID(id))
	check(t, e)
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestReliabilityCrashConsumer$")
	cmd.Env = []string{"TEST_RESTART_NS=" + p.Namespace, "TEST_REPLAY_BROKER=" + url, "TESSORA_TEST_DATABASE=" + os.Getenv("TESSORA_TEST_DATABASE")}
	out, e := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(e, &exit) || exit.ExitCode() != 76 {
		t.Fatalf("crash %v %s", e, out)
	}
	l.count("outputs WHERE ns=$1", 1)
	l.count("history WHERE ns=$1 AND event_type='JOIN_RELEASED'", 0)
	ci, e = c.Info(ctx)
	check(t, e)
	if ci.NumAckPending != 1 || ci.AckFloor.Stream != 0 {
		t.Fatal("missing unacked result")
	}
	check(t, b.DB.Rebuild(ctx, b.Service))
	msg, e := c.Next(jetstream.FetchMaxWait(6 * time.Second))
	check(t, e)
	meta, e := msg.Metadata()
	check(t, e)
	if meta.Sequence.Stream != pub.Sequence || meta.NumDelivered != 2 {
		t.Fatal(meta)
	}
	req := httptest.NewRequest("POST", "/v1/namespaces/"+p.Namespace+"/"+path+"/decisions", bytes.NewReader(body)).WithContext(ctx)
	req.Header.Set("Authorization", "Bearer "+l.sessions["john"].Token)
	req.Header.Set("Idempotency-Key", rand.Text())
	res := httptest.NewRecorder()
	tx, e := l.admin.Begin(ctx)
	check(t, e)
	defer tx.Rollback(t.Context())
	var pid int
	check(t, tx.QueryRow(ctx, "SELECT pg_backend_pid() FROM wf.runs WHERE tenant=$1 AND ns=$2 AND id=$3 FOR UPDATE", p.Tenant, p.Namespace, run.ID).Scan(&pid))
	done := make(chan error, 2)
	go func() { l.api.ServeHTTP(res, req); done <- nil }()
	go func() { done <- l.receipt(in) }()
	for {
		var blocked int
		check(t, tx.QueryRow(ctx, `WITH RECURSIVE waiting(pid) AS (
 SELECT $1::integer UNION SELECT l.pid FROM pg_locks l JOIN waiting w ON w.pid=ANY(pg_blocking_pids(l.pid)) WHERE NOT l.granted
 ) SELECT count(*)-1 FROM waiting`, pid).Scan(&blocked))
		if blocked == 2 {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("returned before contention %v", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(5 * time.Millisecond):
		}
	}
	// Inbox replay must be able to ACK even while both new facts wait.
	check(t, b.Receive(ctx, msg))
	check(t, tx.Commit(ctx))
	for range 2 {
		check(t, <-done)
	}
	if res.Code != 200 {
		t.Fatal(res.Code)
	}
	l.count("runs WHERE ns=$1 AND state='COMPLETED'", 1)
	l.count("history WHERE ns=$1 AND event_type='TASK_SUCCEEDED'", 1)
	l.count("history WHERE ns=$1 AND event_type='JOIN_RELEASED'", 1)
	l.count("human_task WHERE ns=$1 AND status='DECIDED'", 1)
	l.count("signals WHERE ns=$1 AND consumed_by IS NOT NULL", 1)
	l.count("outputs WHERE ns=$1", 1)
	ci, e = c.Info(ctx)
	check(t, e)
	if ci.NumAckPending != 0 || ci.AckFloor.Stream != pub.Sequence {
		t.Fatal(ci.AckFloor)
	}
	t.Logf("consumer exit=76, sequence=%d, deliveries=%d, blocked writers=%d, ack floor=%d", pub.Sequence, meta.NumDelivered, 2, ci.AckFloor.Stream)
}
