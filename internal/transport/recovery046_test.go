package transport

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats.go/jetstream"
)

// The SDK process exits after the server commits the claim, before the
// worker can decode the lease, execute the task or ACK its WORK delivery.
type exitOnClaim046 struct{}

func (exitOnClaim046) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := http.DefaultTransport.RoundTrip(r)
	if err == nil && resp.StatusCode == http.StatusOK && strings.HasSuffix(r.URL.Path, "/claim") {
		os.Exit(86)
	}
	return resp, err
}

func crash046(t *testing.T, access access044) int {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestWorker044$")
	cmd.Env = []string{"TESSORA_PILOT_WORKER=1", "EXIT_AFTER_CLAIM_046=1"}
	cmd.Dir = t.TempDir()
	in, err := cmd.StdinPipe()
	check(t, err)
	defer in.Close()
	check(t, cmd.Start())
	sendErr := json.NewEncoder(in).Encode(access)
	err = cmd.Wait()
	check(t, sendErr)
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 86 {
		t.Fatalf("worker missed crash boundary: %v", err)
	}
	return exit.ExitCode()
}

var lostAck046 = errors.New("result ACK withheld")

type unacked046 struct{ jetstream.Msg }

func (unacked046) DoubleAck(context.Context) error { return lostAck046 }

// Run while the two seed Map windows are queued, before either normal
// relay starts. A single publication makes the WORK sequence unambiguous.
func recover046(t *testing.T, a, b *pilot044, gate *FairGate, restart access044) {
	t.Helper()
	if gate == nil {
		t.Fatal("recovery pilot requires a shared dispatch gate")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	js := a.broker.JS
	work, e := js.Consumer(ctx, "WORK", "work-acme-echo")
	check(t, e)
	setWait := func(c jetstream.Consumer, stream string, wait time.Duration) (jetstream.Consumer, time.Duration) {
		info, e := c.Info(ctx)
		check(t, e)
		cfg := info.Config
		cfg.AckWait = wait
		updated, e := js.UpdateConsumer(ctx, stream, cfg)
		check(t, e)
		actual, e := updated.Info(ctx)
		check(t, e)
		if actual.Config.AckWait != wait {
			t.Fatal("consumer AckWait mismatch")
		}
		return updated, info.Config.AckWait
	}
	work, workWait := setWait(work, "WORK", 2*time.Second)
	var resultWait time.Duration
	a.consumer, resultWait = setWait(a.consumer, "RESULTS", 2*time.Second)
	dispatch := func(p *pilot044) string {
		lane, e := NewFairLane(p.broker, gate, 4)
		check(t, e)
		d, e := lane.lanes[0].dispatcher.Dispatch(ctx)
		check(t, e)
		if d.ID == "" || d.Pool != "echo" {
			t.Fatal("seed dispatch missing")
		}
		return d.ID
	}
	next := func(p *pilot044) jetstream.Msg {
		m, e := p.consumer.Next(jetstream.FetchMaxWait(10 * time.Second))
		check(t, e)
		return m
	}
	id := dispatch(a)
	code := crash046(t, restart)
	info, e := work.Info(ctx)
	check(t, e)
	if info.Delivered.Stream != 1 || info.Delivered.Consumer != 1 || info.NumAckPending != 1 || info.AckFloor.Stream != 0 {
		t.Fatal("missing unacknowledged first delivery")
	}
	var attempt, task string
	check(t, a.admin.QueryRow(ctx, `SELECT a.id,t.id FROM wf.tasks t JOIN wf.attempts a
    ON (a.tenant,a.ns,a.task_id)=(t.tenant,t.ns,t.id)
    WHERE t.tenant='acme' AND t.ns='lab' AND t.dispatch_id=$1 AND t.state='RUNNING'
    AND t.epoch=1 AND a.epoch=1 AND a.expires_at>clock_timestamp()`, id).Scan(&attempt, &task))
	if a.count044("outputs WHERE tenant=$1 AND ns='lab'") != 0 || a.count044("tasks WHERE tenant=$1 AND ns='lab' AND state='QUEUED'") == 0 {
		t.Fatal("missing backlog at worker exit")
	}

	// Confirm a different tenant can make progress before replacement.
	dispatch(b)
	check(t, b.broker.Receive(ctx, next(b)))
	peer := b.count044("outputs WHERE tenant=$1 AND ns='lab'")
	if peer != 1 {
		t.Fatal("peer stalled during worker loss")
	}
	launch044(t, restart)
	first := next(a)
	var f result
	check(t, json.Unmarshal(first.Data(), &f))
	if f.TaskID != task || f.DispatchID != id || f.AttemptID != attempt || f.Epoch != 1 || f.Status != "success" {
		t.Fatal("replacement did not use the original claim")
	}
	md, e := first.Metadata()
	check(t, e)
	if md.NumDelivered != 1 || md.Sequence.Stream != 1 {
		t.Fatal("unexpected first result sequence")
	}
	if !errors.Is(a.broker.Receive(ctx, unacked046{first}), lostAck046) {
		t.Fatal("missed result ACK boundary")
	}
	// Both relays are stopped. Any extra parent or child event, dispatch,
	// task, timer or receipt here would be a second application of the result.
	history := func() string {
		var h string
		check(t, a.admin.QueryRow(ctx, `SELECT jsonb_build_array(
          (SELECT jsonb_agg(to_jsonb(h) ORDER BY run_id,sequence) FROM wf.history h WHERE tenant=$1 AND ns='lab'),
          (SELECT count(*) FROM wf.outbox WHERE tenant=$1 AND ns='lab'),
          (SELECT count(*) FROM wf.tasks WHERE tenant=$1 AND ns='lab'),
          (SELECT count(*) FROM wf.timers WHERE tenant=$1 AND ns='lab'),
          (SELECT count(*) FROM wf.inbox WHERE tenant=$1 AND ns='lab'))::text`, a.scope.Tenant).Scan(&h))
		return h
	}
	before := history()
	if a.count044("outputs WHERE tenant=$1 AND ns='lab'") != 1 {
		t.Fatal("result not committed before ACK loss")
	}
	replay := next(a)
	r, e := replay.Metadata()
	check(t, e)
	if r.Sequence.Stream != md.Sequence.Stream || r.NumDelivered != 2 || !bytes.Equal(replay.Data(), first.Data()) {
		t.Fatal("missing original result replay")
	}
	check(t, a.broker.Receive(ctx, replay))
	attempts := a.count044("attempts WHERE tenant=$1 AND ns='lab'")
	outputs := a.count044("outputs WHERE tenant=$1 AND ns='lab'")
	if history() != before || attempts != 1 || outputs != 1 {
		t.Fatal("duplicate effects after result replay")
	}
	var deliveries [2]uint64
	for i, c := range []jetstream.Consumer{work, a.consumer} {
		ci, e := c.Info(ctx)
		check(t, e)
		deliveries[i] = ci.Delivered.Consumer
		if ci.Delivered.Consumer != 2 || ci.Delivered.Stream != 1 || ci.AckFloor.Stream != 1 || ci.NumAckPending != 0 {
			t.Fatal("delivery not fully reconciled")
		}
	}
	setWait(work, "WORK", workWait)
	a.consumer, _ = setWait(a.consumer, "RESULTS", resultWait)
	t.Logf("RECOVERY046 worker_exit=%d peer_outputs=%d work_deliveries=%d result_deliveries=%d attempts=%d outputs=%d work_wait=%s result_wait=%s",
		code, peer, deliveries[0], deliveries[1], attempts, outputs, workWait, resultWait)
}
