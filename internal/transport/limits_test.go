package transport

import (
	"context"
	"sync"
	"testing"
	"time"

	"example.com/tessora/internal/runtime"
	"example.com/tessora/internal/store"
	sdk "example.com/tessora/sdk/go"
)

// open counts the leases of a pool that are held now and end within the
// given number of seconds.
func (l *runtimeLab) open(pool string, within int) int {
	l.t.Helper()
	return testSQL(l.t, l.b, `SELECT count(*) FROM wf.attempts a JOIN wf.tasks k ON (k.tenant,k.ns,k.id)=(a.tenant,a.ns,a.task_id)
 WHERE k.pool=$1 AND a.disposition IS NULL AND a.expires_at>clock_timestamp() AND a.expires_at<=clock_timestamp()+make_interval(secs=>$2)`, pool, within)
}

// Work item 12. The lease, the task time and the slots of a pool are the
// deployment's settings. A pool that sets them runs more than two tasks at
// once, and a task for longer than a lease, while another pool keeps the
// defaults.
func TestPoolLimits(t *testing.T) {
	l := newRuntimeLab(t)
	// A lease shorter than a deployment may set, so that the test outlives
	// one. The task time is longer than the lease.
	const lease, limit, slots = 3, 8, 4
	l.b.DB.PoolLimits = map[string]store.PoolLimits{"echo": {LeaseSeconds: lease, TaskSeconds: limit, Slots: slots}}
	_, err := l.b.Setup(l.ctx)
	check(t, err)
	for pool, want := range map[string]int{"echo": 2 * slots, "length": 2} {
		c, err := l.b.JS.Consumer(l.ctx, "WORK", "work-"+l.b.Service.Tenant+"-"+pool)
		check(t, err)
		if got := c.CachedInfo().Config.MaxAckPending; got != want {
			t.Fatalf("pool %s hands out %d unclaimed dispatches, want %d", pool, got, want)
		}
	}
	l.service()
	l.results()
	// A Runtime is told its pool's lease when it registers.
	for pool, want := range map[string][2]int{"echo": {lease, 1}, "length": {60, 20}} {
		if _, got, code := l.client(pool, "probe", "sidecar", 1); code != "" || got.Lease != want[0] || got.Renew != want[1] {
			t.Fatalf("pool %s registered with lease %d and renewal %d, want %v: %s", pool, got.Lease, got.Renew, want, code)
		}
	}
	for range slots {
		l.start()
	}
	echo := l.runtime("echo", "pod-a", l.url, func(o *runtime.Options) { o.Slots = slots })
	l.active(echo)
	began := time.Now()
	var held []*runtime.Task
	for range slots {
		task := l.take(echo)
		if left := time.Until(task.Deadline); left <= (limit-4)*time.Second || left > limit*time.Second {
			t.Fatalf("the task may run for %s, want the pool's %d seconds", left, limit)
		}
		held = append(held, task)
	}
	if got := l.open("echo", lease); got != slots {
		t.Fatalf("%d tasks are held at once under a lease of %d seconds, want %d", got, lease, slots)
	}
	// Longer than one lease. The Runtime renews each task, and each
	// renewal is of the pool's length.
	time.Sleep(time.Until(began.Add((lease + 2) * time.Second)))
	if got := l.open("echo", lease); got != slots {
		t.Fatalf("%d tasks are held after %s, want %d", got, time.Since(began), slots)
	}
	for _, task := range held {
		if delivered, err := echo.Complete(l.ctx, task.ID, map[string]any{"text": "hello"}); err != nil || !delivered {
			t.Fatal("complete: ", delivered, err)
		}
	}
	l.until("the results", func() bool {
		return testSQL(t, l.b, "SELECT count(*) FROM wf.outputs o JOIN wf.tasks k ON (k.tenant,k.ns,k.id)=(o.tenant,o.ns,o.task_id) WHERE k.pool='echo'") == slots
	})
	if testSQL(t, l.b, "SELECT count(*) FROM wf.attempts a JOIN wf.tasks k ON (k.tenant,k.ns,k.id)=(a.tenant,a.ns,a.task_id) WHERE k.pool='echo'") != slots {
		t.Fatal("a task was attempted twice")
	}
	// The other pool keeps the defaults. Its SDK worker asks for three
	// slots of its own and finishes every task.
	worker := sdk.Worker{JS: l.b.JS, Tenant: l.b.Service.Tenant, Namespace: "lab", Pool: "length", Slots: 3, Capacity: sdk.CapacityFor(3)}
	ctx, cancel := context.WithCancel(l.ctx)
	stopped := make(chan struct{})
	go func() { defer close(stopped); _ = worker.Run(ctx) }()
	defer func() { cancel(); <-stopped }()
	l.until("the embedded session", l.count("runtime_session WHERE pool='length' AND mode='embedded' AND slots=3 AND closed_at IS NULL"))
	l.until("the length results", func() bool {
		return testSQL(t, l.b, "SELECT count(*) FROM wf.outputs o JOIN wf.tasks k ON (k.tenant,k.ns,k.id)=(o.tenant,o.ns,o.task_id) WHERE k.pool='length'") == slots
	})
	if testSQL(t, l.b, "SELECT count(*) FROM wf.runs WHERE state='COMPLETED'") != slots {
		t.Fatal("a run did not complete")
	}
}

// A pool without settings keeps a lease of one minute and a task time of 45
// seconds.
func TestPoolDefaults(t *testing.T) {
	l := newRuntimeLab(t)
	l.service()
	l.start()
	echo := l.runtime("echo", "pod-a", l.url, nil)
	l.active(echo)
	task := l.take(echo)
	if left := time.Until(task.Deadline); left <= 35*time.Second || left > 45*time.Second {
		t.Fatalf("the task may run for %s, want 45 seconds", left)
	}
	if l.open("echo", 60) != 1 || l.open("echo", 50) != 0 {
		t.Fatal("the lease is not one minute")
	}
}

// A pool may set a lease that is shorter than its task time. A grant that
// reaches the Runtime when that lease is over, counted from the first send
// of the request, is not handed to the worker, although the task's time is
// not over: the kernel dispatches a task whose lease ended again, and the
// worker would run it beside the next one.
func TestGrantAfterLease(t *testing.T) {
	l := newRuntimeLab(t)
	l.b.DB.PoolLimits = map[string]store.PoolLimits{"length": {LeaseSeconds: 15, TaskSeconds: 120}}
	var mu sync.Mutex
	var ahead time.Duration
	clock := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return time.Now().Add(ahead)
	}
	h := l.host(clock)
	l.results()
	rt := l.runtime("length", "pod-a", l.url, func(o *runtime.Options) { o.Now, o.Renew = clock, 20*time.Second })
	l.active(rt)
	// The Controller grants the first send, and the three replies of the
	// first delivery are lost.
	h.set(func() { h.lose["claim"] = 3 })
	l.start()
	sends := func() int {
		h.mu.Lock()
		defer h.mu.Unlock()
		return len(h.seen["claim"])
	}
	l.until("three lost grants", func() bool {
		if task, _ := rt.Next(l.ctx, time.Second); task != nil {
			t.Fatal("a task without a grant")
		}
		return sends() == 3
	})
	// The dispatch comes again 20 seconds after the first send: past the
	// lease of 15 seconds and long before the task time of 120.
	mu.Lock()
	ahead = 20 * time.Second
	mu.Unlock()
	l.until("the repeated claim", func() bool {
		if task, _ := rt.Next(l.ctx, time.Second); task != nil {
			t.Fatal("the Runtime handed out a task whose lease was over, with ", time.Until(task.Deadline), " of task time left")
		}
		return h.count(h.done, "claim") >= 4
	})
	if task, _ := rt.Next(l.ctx, time.Second); task != nil || len(rt.Metadata().Tasks) != 0 {
		t.Fatal("the Runtime holds a task whose lease was over: ", rt.Metadata().Tasks)
	}
}

// Work item 41. The Controller counts a task against the session's slots
// until its lease ends, whatever the Runtime did with it. The Runtime counts
// it as long, so that it claims no dispatch which the Controller would
// refuse as full: a refusal that lasts spends one of the ten deliveries of
// the dispatch, and a dispatch with none left is not handed out again.
//
// letGo takes the only slot of a Runtime with a task and lets the task go
// with drop. It requires that the next task waits for the end of the lease,
// that both tasks are then handed out, and that the broker delivered each
// dispatch once.
func (l *runtimeLab) letGo(limit int, drop func(echo testRuntime, first *runtime.Task)) {
	t := l.t
	t.Helper()
	const lease = 14
	l.b.DB.PoolLimits = map[string]store.PoolLimits{"echo": {LeaseSeconds: lease, TaskSeconds: limit}}
	_, err := l.b.Setup(l.ctx)
	check(t, err)
	l.service()
	l.results()
	l.start()
	echo := l.runtime("echo", "pod-a", l.url, func(o *runtime.Options) { o.Slots = 1 })
	l.active(echo)
	first := l.take(echo)
	began := time.Now()
	drop(echo, first)
	if _, held := echo.Held(first.ID); held {
		t.Fatal("the Runtime still holds the task")
	}
	l.start()
	// The second task waits for the slot. Both are done once the lease of
	// the first has ended and it was dispatched again.
	seen := map[string]bool{}
	for time.Since(began) < (lease+10)*time.Second && len(seen) < 2 {
		// As the scheduler does: a task whose lease ended is dispatched
		// again.
		check(t, l.b.DB.Expire(l.ctx, l.b.Service))
		for range 4 {
			check(t, l.b.Relay(l.ctx, nil))
		}
		task, _ := echo.Next(l.ctx, time.Second)
		if task == nil {
			continue
		}
		if len(seen) == 0 && time.Since(began) < (lease-1)*time.Second {
			t.Fatal("a task was granted while the first one held the only slot, after ", time.Since(began))
		}
		seen[task.Context.TaskID] = true
		if delivered, err := echo.Complete(l.ctx, task.ID, map[string]any{"text": "hello"}); err != nil || !delivered {
			t.Fatal("complete: ", delivered, err)
		}
	}
	if len(seen) != 2 || !seen[first.Context.TaskID] {
		t.Fatalf("%d of 2 tasks were handed out within %s of a lease of %d seconds: %v", len(seen), time.Since(began).Round(time.Second), lease, seen)
	}
	// The pool had three dispatches: one for each task, and one more for
	// the task that was let go. The broker handed each out once, so no
	// delivery was spent on a claim that the Controller refused.
	c, err := l.b.JS.Consumer(l.ctx, "WORK", "work-"+l.b.Service.Tenant+"-echo")
	check(t, err)
	info, err := c.Info(l.ctx)
	check(t, err)
	if info.Delivered.Consumer != 3 || info.NumRedelivered != 0 {
		t.Fatalf("the broker made %d deliveries of 3 dispatches, %d of them again", info.Delivered.Consumer, info.NumRedelivered)
	}
}

// A worker gives up a task at the end of the task's time and sends nothing
// about it.
func TestAbandonedTaskKeepsItsSlot(t *testing.T) {
	newRuntimeLab(t).letGo(2, func(echo testRuntime, first *runtime.Task) { echo.Abandon(first.ID) })
}

// An operator disables a pool while a task runs and enables it again before
// the task's lease ends. The Controller refuses the renewal in between, and
// the Runtime lets the task go. The lease that the Controller granted runs
// on.
func TestRefusedRenewalKeepsItsSlot(t *testing.T) {
	l := newRuntimeLab(t)
	l.letGo(600, func(echo testRuntime, first *runtime.Task) {
		l.set(store.RuntimeChange{Pool: "echo", State: "DISABLED", Reason: "test"})
		l.until("the refused renewal", func() bool { cancelled, _ := echo.Heartbeat(first.ID); return cancelled })
		if _, reason := echo.Heartbeat(first.ID); reason != "lease_lost" {
			t.Fatal("the task was lost for another reason: ", reason)
		}
		l.set(store.RuntimeChange{Pool: "echo", State: "ACTIVE", Reason: "test"})
		l.active(echo)
	})
}
