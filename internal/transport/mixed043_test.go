package transport

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"example.com/tessora/internal/store"
)

func TestTraffic043Mixed(t *testing.T) { mixed043(t, 64, 32) }
func TestTraffic043Scale(t *testing.T) {
	if os.Getenv("TESSORA_TRAFFIC_SCALE") != "1" {
		t.Skip("opt-in multi-tenant load")
	}
	mixed043(t, 1000, 250)
}

// Exercise two real namespace schedulers with different rollouts. Alternate
// single-item and multi-window trees and replay every tenth admission.
func mixed043(t *testing.T, heavy, light int) {
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Minute)
	defer cancel()
	type lane struct {
		l                        *lab
		job, path                string
		src, dst                 store.Release
		total, percent, old, new int
		samples                  []time.Duration
	}
	lanes := []*lane{{l: operatorLab(t), total: heavy, percent: 30}, {l: operatorLab(t), total: light, percent: 70}}
	b := lanes[1].l
	b.scope.Tenant = "beta"
	b.exec("INSERT INTO wf.member(tenant,ns,actor,issuer,subject,role,unit) VALUES('beta',$1,'ops','https://test.invalid','ops','workflow-operator','sales')")
	session, e := b.db.NewSession(ctx, b.scope, "https://test.invalid", "ops", b.now.Add(time.Hour))
	check(t, e)
	b.sessions["ops"] = session
	b.api = AccessHandler(b.db, b.scope, nil)
	for _, v := range lanes {
		l := v.l
		v.src, v.dst = l.upgradePair(map040(l.mixedRelease(mixedForward).Digest))
		root := l.mixedStart(v.src, obj{"items": []any{"seed"}})
		v.path, v.job = job043(l, root.ID, v.dst)
		traffic043Set(t, l, "ops", v.path, v.job, 0, v.percent, 200)
	}
	send := func(v *lane, start, count int) error {
		owner := v.l.scope
		owner.Actor = "bob"
		for i := start; i < start+count; i++ {
			items := []any{"first"}
			if i%2 == 0 {
				items = append(items, "second", "third")
			}
			key, business := rand.Text(), fmt.Sprintf("cohort-%d", i)
			// Force both cohorts to be exercised even in the small CI sample.
			if i < 2 {
				for salt := 0; salt < 1024; salt++ {
					business = fmt.Sprintf("probe-%d-%d", i, salt)
					raw, _ := json.Marshal([]string{owner.Tenant, owner.Namespace, v.job, business})
					sum := sha256.Sum256(raw)
					if (binary.BigEndian.Uint64(sum[:8])%100 < uint64(v.percent)) == (i == 0) {
						break
					}
				}
			}
			before := time.Now()
			r, e := v.l.db.StartRouted(ctx, owner, key, v.job, business, obj{"items": items})
			if e != nil {
				return e
			}
			v.samples = append(v.samples, time.Since(before))
			if i%10 == 0 {
				replay, e := v.l.db.StartRouted(ctx, owner, key, v.job, business, obj{"items": items})
				if e != nil || replay.ID != r.ID {
					return fmt.Errorf("replay %d: %v", i, e)
				}
			}
		}
		return nil
	}
	failures := make(chan error, 4)
	var wg sync.WaitGroup
	parallel := func(f func() error) { wg.Add(1); go func() { defer wg.Done(); failures <- f() }() }
	wait := func(n int) {
		wg.Wait()
		for range n {
			check(t, <-failures)
		}
	}
	began := time.Now()
	for _, v := range lanes {
		parallel(func() error { return send(v, 0, v.total) })
	}
	wait(2)
	for _, v := range lanes {
		l := v.l
		st := upgrade042Status(t, l, v.path, v.job, 1)["traffic"].(obj)
		v.old, v.new = int(st["sourceStarts"].(float64)), int(st["destinationStarts"].(float64))
		if v.old+v.new != v.total || v.old == 0 || v.new == 0 {
			t.Fatal(st)
		}
		traffic043Set(t, l, "ops", v.path, v.job, 1, 100, 200)
		l.call("ops", v.path, obj{"action": "autoUpgrade", "job": v.job}, 200)
	}
	cut := time.Now()
	for _, v := range lanes {
		parallel(func() error { return send(v, v.total, v.total/2) })
		parallel(func() error {
			l := v.l
			stepCtx, stop := context.WithCancel(ctx)
			defer stop()
			var failure error
			RunUpgrades(stepCtx, func(c context.Context, limit int) (bool, error) {
				worked, e := l.db.StepUpgrade(c, l.scope, limit)
				var finished bool
				if e == nil {
					e = l.admin.QueryRow(c, "SELECT phase='finished' FROM wf.upgrade_job WHERE tenant=$1 AND ns=$2 AND id=$3", l.scope.Tenant, l.scope.Namespace, v.job).Scan(&finished)
				}
				if e != nil || finished {
					failure = e
					stop()
				}
				return worked, e
			})
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return failure
		})
	}
	wait(4)
	for _, v := range lanes {
		l := v.l
		st := upgrade042Status(t, l, v.path, v.job, 1)
		if st["phase"] != "finished" || st["automatic"].(obj)["moved"] != float64(v.old+1) || st["traffic"].(obj)["destinationStarts"] != float64(v.total/2) {
			t.Fatal(st)
		}
		var n int
		check(t, l.admin.QueryRow(ctx, `SELECT count(*) FROM wf.traffic_start a
 JOIN wf.upgrade_traffic x USING(tenant,ns,job,revision)
 JOIN wf.runs r ON (r.tenant,r.ns,r.id)=(a.tenant,a.ns,a.run_id)
 LEFT JOIN wf.upgrade_item i ON (i.tenant,i.ns,i.job,i.run_id)=(a.tenant,a.ns,a.job,a.run_id)
 LEFT JOIN wf.runs successor ON (successor.tenant,successor.ns,successor.id)=(a.tenant,a.ns,i.successor)
 WHERE a.tenant=$1 AND a.ns=$2 AND a.job=$3 AND a.destination=(a.bucket<x.percent)
 AND ((a.destination AND r.release_id=$5 AND i.run_id IS NULL)
 OR (NOT a.destination AND r.release_id=$4 AND r.state='CONTINUED' AND i.result='migrated' AND successor.release_id=$5))`, l.scope.Tenant, l.scope.Namespace, v.job, v.src.ID, v.dst.ID).Scan(&n))
		if n != len(v.samples) {
			t.Fatalf("routed or successor mismatch %d/%d", n, len(v.samples))
		}
		slices.Sort(v.samples)
		t.Logf("tenant %s split %d%% source %d destination %d promoted starts %d moved %d p95 %s p99 %s", l.scope.Tenant, v.percent, v.old, v.new, v.total/2, v.old+1, v.samples[n*95/100], v.samples[n*99/100])
	}
	t.Log("mixed elapsed", time.Since(began), "promotion and drain", time.Since(cut))
}
