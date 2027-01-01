package transport

import (
	"context"
	"crypto/rand"
	"errors"
	"testing"
	"time"

	"github.com/nats-io/nats.go/jetstream"

	"example.com/tessora/internal/store"
)

// relay publishes what is due in the outbox, as the scheduler does.
func (l *runtimeLab) relay() {
	l.t.Helper()
	for range 6 {
		check(l.t, l.b.Relay(l.ctx, nil))
	}
}

// waiting says whether the pool's consumer has a dispatch to hand out.
func (l *runtimeLab) waiting(pool string) bool {
	l.t.Helper()
	c, err := l.b.JS.Consumer(l.ctx, "WORK", "work-"+l.b.Service.Tenant+"-"+pool)
	check(l.t, err)
	info, err := c.Info(l.ctx)
	check(l.t, err)
	return info.NumPending+uint64(info.NumAckPending) > 0
}

func (l *runtimeLab) status(run string) string {
	l.t.Helper()
	for _, state := range []string{"RUNNING", "INCIDENT", "COMPLETED", "PAUSED", "PAUSING", "WAITING"} {
		if testSQL(l.t, l.b, "SELECT count(*) FROM wf.runs WHERE id=$1 AND state=$2 AND snapshot->>'Status'=$2", run, state) == 1 {
			return state
		}
	}
	return "other"
}

// fail claims a dispatch in the store and reports a failure for it.
func (l *runtimeLab) fail(run string, f result, retryable bool) (int, error) {
	l.t.Helper()
	worker := l.b.Workers[f.Pool]
	lease, err := l.b.DB.Claim(l.ctx, worker, key(), f.TaskID, f.DispatchID)
	check(l.t, err)
	return lease.Epoch, l.b.DB.Apply(l.ctx, worker, rand.Text(), store.Result{Run: run, Task: f.TaskID, Dispatch: f.DispatchID,
		Attempt: lease.Attempt, Epoch: lease.Epoch, Status: "failure", Payload: store.Object{}, Retryable: retryable})
}

// Work item 3. A failure that the worker calls retryable queues the task
// again, and the new dispatch stays in the outbox for a wait that doubles.
// The allowance is the one that a lost lease already had: three claims.
func TestRetryableFailure(t *testing.T) {
	if got := []time.Duration{store.RetryDelay(0), store.RetryDelay(1), store.RetryDelay(2), store.RetryDelay(6), store.RetryDelay(7), store.RetryDelay(16), store.RetryDelay(1 << 40)}; got[0] != time.Second || got[1] != time.Second ||
		got[2] != 2*time.Second || got[3] != 32*time.Second || got[4] != time.Minute || got[5] != time.Minute || got[6] != time.Minute {
		t.Fatal("retry delay: ", got)
	}
	l := newRuntimeLab(t)
	b := l.b
	run := l.start()
	first := l.next("length")

	began := time.Now()
	epoch, err := l.fail(run.ID, first, true)
	check(t, err)
	if epoch != 1 || l.status(run.ID) != "RUNNING" {
		t.Fatal("a retryable failure with attempts left stopped the run: ", epoch, l.status(run.ID))
	}
	// One durable wait, recorded in the history and in the outbox row.
	if testSQL(t, b, `SELECT count(*) FROM wf.history WHERE run_id=$1 AND event_type='TASK_RETRY_SCHEDULED'
 AND payload->>'taskId'=$2 AND payload->>'epoch'='1' AND payload->>'delaySeconds'='1' AND (payload->>'dueAt')::timestamptz>now()`, run.ID, first.TaskID) != 1 ||
		testSQL(t, b, "SELECT count(*) FROM wf.history WHERE run_id=$1 AND event_type='INCIDENT_OPENED'", run.ID) != 0 ||
		testSQL(t, b, `SELECT count(*) FROM wf.tasks t JOIN wf.outbox o ON o.id=t.dispatch_id WHERE t.id=$1 AND t.state='QUEUED' AND t.epoch=1
 AND t.dispatch_id<>$2 AND t.due_at IS NULL AND o.published_at IS NULL AND o.due_at>now() AND o.due_at<=now()+interval '1 second'`, first.TaskID, first.DispatchID) != 1 ||
		testSQL(t, b, "SELECT count(*) FROM wf.attempts WHERE task_id=$1 AND epoch=1 AND disposition='failure'", first.TaskID) != 1 {
		t.Fatal("the retry was not scheduled as one delayed dispatch")
	}
	// The relay leaves the dispatch alone until it is due.
	l.relay()
	if l.waiting("length") {
		t.Fatal("the retry was dispatched before its wait was over, after ", time.Since(began))
	}
	// The old dispatch and the closed attempt have no authority left.
	if _, err = b.DB.Claim(l.ctx, b.Workers["length"], key(), first.TaskID, first.DispatchID); !errors.Is(err, store.ErrStale) {
		t.Fatal("the failed dispatch was claimed again: ", err)
	}
	l.until("the first retry", func() bool { l.relay(); return l.waiting("length") })
	if waited := time.Since(began); waited < time.Second {
		t.Fatal("the first retry came after ", waited)
	}
	second := l.next("length")
	if second.TaskID != first.TaskID || second.DispatchID == first.DispatchID {
		t.Fatal("the retry is not the same task under a new dispatch")
	}

	began = time.Now()
	epoch, err = l.fail(run.ID, second, true)
	check(t, err)
	if epoch != 2 || testSQL(t, b, "SELECT count(*) FROM wf.history WHERE run_id=$1 AND event_type='TASK_RETRY_SCHEDULED' AND payload->>'epoch'='2' AND payload->>'delaySeconds'='2'", run.ID) != 1 {
		t.Fatal("the second wait is not two seconds")
	}
	time.Sleep(1200 * time.Millisecond)
	l.relay()
	if l.waiting("length") {
		t.Fatal("the second retry came after ", time.Since(began))
	}
	l.until("the second retry", func() bool { l.relay(); return l.waiting("length") })
	third := l.next("length")

	// The third claim is the last. A retryable failure of it is the task's
	// failure, with the code that operator retry and compensation act on.
	epoch, err = l.fail(run.ID, third, true)
	check(t, err)
	if epoch != store.MaxAttempts || l.status(run.ID) != "INCIDENT" ||
		testSQL(t, b, "SELECT count(*) FROM wf.history WHERE run_id=$1 AND event_type='INCIDENT_OPENED' AND payload->>'code'='TASK_FAILED' AND payload->>'taskId'=$2", run.ID, first.TaskID) != 1 ||
		testSQL(t, b, "SELECT count(*) FROM wf.history WHERE run_id=$1 AND event_type='TASK_RETRY_SCHEDULED'", run.ID) != 2 ||
		testSQL(t, b, "SELECT count(*) FROM wf.tasks WHERE id=$1 AND state='FAILED' AND epoch=3", first.TaskID) != 1 {
		t.Fatal("the last attempt's failure did not open the incident")
	}
	l.relay()
	if l.waiting("length") {
		t.Fatal("a failed task was dispatched again")
	}
}

// A failure without the word retryable is permanent on the first attempt,
// and so is an unknown outcome whatever the message says: an ambiguous
// write is looked up, never repeated.
func TestPermanentFailureNotRetried(t *testing.T) {
	for name, status := range map[string]string{"failure": "failure", "unknown": "unknown"} {
		t.Run(name, func(t *testing.T) {
			l := newRuntimeLab(t)
			b := l.b
			run := l.start()
			f := l.next("length")
			worker := b.Workers["length"]
			lease, err := b.DB.Claim(l.ctx, worker, key(), f.TaskID, f.DispatchID)
			check(t, err)
			check(t, b.DB.Apply(l.ctx, worker, rand.Text(), store.Result{Run: run.ID, Task: f.TaskID, Dispatch: f.DispatchID, Attempt: lease.Attempt, Epoch: lease.Epoch,
				Status: status, Payload: store.Object{}, Retryable: status == "unknown"}))
			code := map[string]string{"failure": "TASK_FAILED", "unknown": "UNKNOWN_OUTCOME"}[status]
			if l.status(run.ID) != "INCIDENT" || testSQL(t, b, "SELECT count(*) FROM wf.history WHERE run_id=$1 AND event_type='INCIDENT_OPENED' AND payload->>'code'=$2", run.ID, code) != 1 ||
				testSQL(t, b, "SELECT count(*) FROM wf.history WHERE run_id=$1 AND event_type='TASK_RETRY_SCHEDULED'", run.ID) != 0 ||
				testSQL(t, b, "SELECT count(*) FROM wf.tasks WHERE id=$1 AND state='FAILED' AND epoch=1", f.TaskID) != 1 {
				t.Fatal("a permanent failure did not open its incident at once")
			}
		})
	}
}

// The phase 3 gate in the lab: a task fails twice, then succeeds, and its
// run completes with nobody attending. The worker is a Runtime's caller, as
// a sidecar's worker is, and the retry crosses the broker both ways.
func TestFailsTwiceThenCompletes(t *testing.T) {
	l := newRuntimeLab(t)
	b := l.b
	l.service()
	l.results()
	relay, stop := context.WithCancel(l.ctx)
	defer stop()
	go func() {
		for relay.Err() == nil {
			_ = b.Relay(relay, nil)
			time.Sleep(20 * time.Millisecond)
		}
	}()
	length, echo := l.runtime("length", "pod-a", l.url, nil), l.runtime("echo", "pod-a", l.url, nil)
	l.active(length, echo)
	run, err := b.DB.Start(l.ctx, b.Service, rand.Text(), l.release, "run-"+rand.Text(), store.Object{"text": "hello"})
	check(t, err)
	other := l.take(echo)
	if _, err = echo.Complete(l.ctx, other.ID, map[string]any{"text": "hello"}); err != nil {
		t.Fatal(err)
	}
	began := time.Now()
	var task string
	for attempt := 1; attempt <= 3; attempt++ {
		got := l.take(length)
		if got.Context.Attempt != attempt || task != "" && got.Context.TaskID != task {
			t.Fatal("attempt ", attempt, " arrived as ", got.Context)
		}
		task = got.Context.TaskID
		if attempt < 3 {
			// A repeat of the call says the same and is the same result.
			for range 2 {
				if delivered, err := length.Fail(l.ctx, got.ID, true); err != nil || !delivered {
					t.Fatal("fail: ", delivered, err)
				}
			}
			if _, err = length.Fail(l.ctx, got.ID, false); err == nil {
				t.Fatal("a repeat that changes retryable was accepted")
			}
			continue
		}
		if _, err = length.Complete(l.ctx, got.ID, map[string]any{"length": 5}); err != nil {
			t.Fatal(err)
		}
	}
	l.until("the completed run", func() bool { return l.status(run.ID) == "COMPLETED" })
	// One second after the first failure and two after the second.
	if waited := time.Since(began); waited < 3*time.Second {
		t.Fatal("three attempts in ", waited)
	}
	if testSQL(t, b, "SELECT count(*) FROM wf.history WHERE run_id=$1 AND event_type='TASK_RETRY_SCHEDULED'", run.ID) != 2 ||
		testSQL(t, b, "SELECT count(*) FROM wf.history WHERE run_id=$1 AND event_type='INCIDENT_OPENED'", run.ID) != 0 ||
		testSQL(t, b, "SELECT count(*) FROM wf.attempts WHERE task_id=$1 AND disposition='failure'", task) != 2 ||
		testSQL(t, b, "SELECT count(*) FROM wf.attempts WHERE task_id=$1 AND disposition='success' AND epoch=3", task) != 1 {
		t.Fatal("the run did not complete by two retries and one success")
	}
}

// A retryable failure that arrives while its run is pausing leaves the task
// queued under the pause. Nothing is dispatched until the run is resumed.
func TestRetryUnderPause(t *testing.T) {
	l := newRuntimeLab(t)
	b := l.b
	run := l.start()
	f := l.next("length")
	worker := b.Workers["length"]
	lease, err := b.DB.Claim(l.ctx, worker, key(), f.TaskID, f.DispatchID)
	check(t, err)
	testSQL(t, b, "UPDATE wf.runs SET state='PAUSING',snapshot=jsonb_set(snapshot,'{Status}','\"PAUSING\"') WHERE id=$1 RETURNING 1", run.ID)
	check(t, b.DB.Apply(l.ctx, worker, rand.Text(), store.Result{Run: run.ID, Task: f.TaskID, Dispatch: f.DispatchID, Attempt: lease.Attempt, Epoch: lease.Epoch,
		Status: "failure", Payload: store.Object{}, Retryable: true}))
	if state := l.status(run.ID); state != "PAUSED" && state != "PAUSING" {
		t.Fatal("a retry ended the pause: ", state)
	}
	if testSQL(t, b, "SELECT count(*) FROM wf.tasks WHERE id=$1 AND state='QUEUED' AND dispatch_id<>$2", f.TaskID, f.DispatchID) != 1 {
		t.Fatal("the task is not queued for its retry")
	}
	time.Sleep(1200 * time.Millisecond)
	l.relay()
	c, err := b.JS.Consumer(l.ctx, "WORK", "work-"+b.Service.Tenant+"-length")
	check(t, err)
	if m, e := c.Next(jetstream.FetchMaxWait(200 * time.Millisecond)); e == nil {
		t.Fatal("a paused run's retry was dispatched: ", string(m.Data()))
	}
}
