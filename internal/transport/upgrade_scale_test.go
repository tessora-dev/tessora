package transport

import (
	"context"
	"crypto/rand"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/store"
)

// Use real signal waits with distinct correlation keys. One shared case
// deliberately keeps authoring and document transfer out of the timer.
func TestUpgrade042Capacity(t *testing.T) {
	if os.Getenv("TESSORA_UPGRADE_SCALE") != "1" {
		t.Skip("opt-in 10000 eligible roots")
	}
	scaleUpgrade(t, 10000)
}
func TestUpgrade042Progress(t *testing.T) { scaleUpgrade(t, 33) }

func scaleUpgrade(t *testing.T, total int) {
	l := cutLab(t)
	ctx, cancel := context.WithTimeout(t.Context(), 18*time.Minute)
	defer cancel()
	in := l.caseInput()
	src := l.upgrade("1.0.0", signalCut)
	dst := l.upgrade("1.1.0", strings.Replace(signalCut, "COMPLETED", "FAILED", 1))
	owner := l.scope
	owner.Actor = "bob"
	start := func(r store.Release) (store.Run, error) {
		input := obj{"caseId": in["caseId"], "revision": float64(1), "poId": rand.Text(), "amount": "50000", "currency": "TWD"}
		return l.db.Start(ctx, owner, rand.Text(), r.ID, rand.Text(), input)
	}
	began := time.Now()
	root, err := l.db.Start(ctx, owner, rand.Text(), src.ID, rand.Text(), in)
	check(t, err)
	ch := make(chan error, 8)
	for lane := range 8 {
		go func() {
			for k := 1 + lane; k < total; k += 8 {
				if _, e := start(src); e != nil {
					ch <- e
					return
				}
			}
			ch <- nil
		}()
	}
	for range 8 {
		check(t, <-ch)
	}
	t.Log("created", total, time.Since(began))
	path := "registry/runs/" + root.ID + "/recovery"
	began = time.Now()
	plan := l.call("ops", path, obj{"action": "planUpgrade", "release": dst.ID, "reference": "OPS-42"}, 200)
	if plan["added"] != float64(total) {
		t.Fatal(plan)
	}
	job := plan["job"].(string)
	t.Log("plan", time.Since(began))
	began = time.Now()
	if approved := l.call("ops", path, obj{"action": "autoUpgrade", "job": job}, 200); approved["phase"] != "planned" {
		t.Fatal(approved)
	}
	// Run the tenant loop while admitting unrelated starts on the target.
	stopped := make(chan struct{})
	errors := make(chan error, 1)
	go func() {
		defer close(stopped)
		RunUpgrades(ctx, func(c context.Context, n int) (bool, error) {
			worked, e := l.db.StepUpgrade(c, l.scope, n)
			if e != nil && ctx.Err() == nil {
				select {
				case errors <- e:
				default:
				}
			}
			return worked, e
		})
	}()
	defer func() { cancel(); <-stopped }()
	var samples []time.Duration
	var phase string
	var drained time.Duration
	var batches int
	for phase != "finished" {
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case e := <-errors:
			t.Fatal(e)
		case <-time.After(100 * time.Millisecond):
		}
		now := time.Now()
		_, err = start(dst)
		check(t, err)
		samples = append(samples, time.Since(now))
		check(t, l.admin.QueryRow(ctx, "SELECT phase,batches FROM wf.upgrade_job j JOIN wf.upgrade_auto a ON (j.tenant,j.ns,j.id)=(a.tenant,a.ns,a.job) WHERE j.ns=$1 AND j.id=$2", l.scope.Namespace, job).Scan(&phase, &batches))
		if phase == "draining" && drained == 0 {
			drained = time.Since(began)
			t.Log("drained", drained)
		}
		if len(samples)%300 == 0 {
			t.Log(phase, batches, time.Since(began))
		}
	}
	cancel()
	<-stopped
	select {
	case e := <-errors:
		t.Fatal(e)
	default:
	}
	ctx = t.Context()
	if batches < 1 {
		t.Fatal("missing background batches")
	}
	l.count("upgrade_log WHERE ns=$1 AND result='batch_error'", 0)
	l.count("runs WHERE ns=$1 AND state='CONTINUED'", total)
	st := upgrade042Status(t, l, path, job, 1)
	auto := st["automatic"].(obj)
	if auto["moved"] != float64(total) || auto["batches"] != float64(batches) || auto["nextAt"] != nil {
		t.Fatal(auto)
	}
	if _, e := start(src); e != kernel.ErrConflict {
		t.Fatal("source admission not fenced", e)
	}
	slices.Sort(samples)
	t.Log("finished", total, "elapsed", time.Since(began), "batches", batches, "target starts", len(samples), "p95", samples[len(samples)*95/100], "p99", samples[len(samples)*99/100])
	l.count("upgrade_item WHERE ns=$1 AND result='migrated'", total)
	l.count("upgrade_log WHERE ns=$1 AND result='migrated'", total)
	l.count("history WHERE ns=$1 AND event_type='SEGMENT_CLOSED'", total)
	var n int
	check(t, l.admin.QueryRow(ctx, `SELECT count(DISTINCT i.successor) FROM wf.upgrade_item i
 JOIN wf.runs r ON (r.tenant,r.ns,r.id)=(i.tenant,i.ns,i.successor)
 JOIN wf.timers t ON (t.tenant,t.ns,t.run_id)=(r.tenant,r.ns,r.id)
 JOIN wf.timers prior ON (prior.tenant,prior.ns,prior.run_id)=(i.tenant,i.ns,i.run_id)
 WHERE i.tenant='acme' AND i.ns=$1 AND i.job=$2 AND r.release_id=$3 AND r.state='WAITING'
 AND t.due_at=prior.due_at AND t.correlation=prior.correlation AND NOT t.cancelled AND prior.cancelled`, l.scope.Namespace, job, dst.ID).Scan(&n))
	if n != total {
		t.Fatalf("%d/%d distinct successors with original deadline", n, total)
	}
	l.sendReceipt(in)
	next := l.segmentStatus(root.ID)["next"].(string)
	if l.segmentStatus(next)["status"] != "FAILED" {
		t.Fatal("signal did not follow the transferred wait to the new suffix")
	}
}
