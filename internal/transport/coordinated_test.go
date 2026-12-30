package transport

import (
	"context"
	"crypto/rand"
	"errors"
	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/store"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func job043(l *lab, root string, dst store.Release) (string, string) {
	path := "registry/runs/" + root + "/recovery"
	return path, l.call("ops", path, obj{"action": "planUpgrade", "release": dst.ID, "reference": "OPS-43"}, 200)["job"].(string)
}

func TestTraffic043Suffix(t *testing.T) {
	l := operatorLab(t)
	child1 := l.mixedRelease(mixedForward)
	child2 := l.mixedRelease(strings.Replace(mixedForward, "version: 1.0.0", "version: 1.1.0", 1))
	prefix := l.mixedRelease(strings.Replace(mixedForward, "name: forward", "name: unchanged", 1))
	flow := func(version, pin string) string {
		return strings.Replace(lifecycle039, "version: 1.0.0", "version: "+version, 1) + `- {id: first, kind: map, deadline: 5m, uses: "release:` + prefix.Digest + `", bind: {limit: 4, window: 2, items: $input.items, project: {text: $item}, returns: {text: {type: string, minLength: 1}}}, edges: {ok: suffix}}
- {id: suffix, kind: call, deadline: 5m, uses: "release:` + pin + `", bind: {input: {text: forwarded}, returns: {text: {type: string, minLength: 1}}}, edges: {ok: done}}
- {id: done, kind: end, outcome: COMPLETED, edges: {}, bind: {answer: $nodes.suffix.output.result.text}}
`
	}
	v1 := l.mixedRelease(flow("1.0.0", child1.Digest))
	v2 := l.mixedRelease(flow("1.1.0", child2.Digest))
	run := l.mixedStart(v1, obj{"items": []any{"a", "b", "c"}})
	due := l.batchDue(run.ID)
	path, job := job043(l, run.ID, v2)
	if s := l.call("ops", path, obj{"action": "scanUpgrade", "job": job, "limit": 4}, 200); s["blocked"] != float64(1) {
		t.Fatal(s)
	}
	traffic043Set(t, l, "ops", path, job, 0, 50, 200)
	l.call("ops", path, obj{"action": "autoUpgrade", "job": job}, 409)
	if got := traffic043Set(t, l, "ops", path, job, 1, 100, 200); got["dependencies"] != float64(2) {
		t.Fatal(got)
	}
	l.call("ops", path, obj{"action": "autoUpgrade", "job": job}, 200)
	upgrade042CheckMigrated(t, upgrade042RunUntilFinished(t, l, path, job, 3, 16), []store.Run{run})
	successor := l.segmentStatus(run.ID)["next"].(string)
	if !l.batchDue(successor).Equal(due) {
		t.Fatal("deadline reset")
	}
	l.restartScheduler()
	for range 3 {
		l.batchTick()
	}
	if s := l.segmentStatus(successor); s["status"] != "COMPLETED" {
		t.Fatal(s)
	}
	traffic043RunCountByRelease(t, l, prefix.ID, 3)
	traffic043RunCountByRelease(t, l, child1.ID, 0)
	traffic043RunCountByRelease(t, l, child2.ID, 1)
}

func TestTraffic043Tree(t *testing.T) {
	l := operatorLab(t)
	old := l.mixedRelease(mixedForward)
	next := l.mixedRelease(strings.Replace(mixedForward, "version: 1.0.0", "version: 1.1.0", 1))
	unrelated := l.mixedRelease(strings.NewReplacer("name: forward", "name: unrelated", "version: 1.0.0", "version: 1.2.0").Replace(mixedForward))
	src := l.mixedRelease(map040(old.Digest))
	dst := l.mixedRelease(strings.Replace(map040(next.Digest), "version: 1.0.0", "version: 1.1.0", 1))
	bad := l.mixedRelease(strings.Replace(map040(unrelated.Digest), "version: 1.0.0", "version: 1.2.0", 1))
	input := obj{"items": []any{"a", "b", "c"}}
	root := l.mixedStart(src, input)
	path, invalid := job043(l, root.ID, bad)
	traffic043Set(t, l, "ops", path, invalid, 0, 100, 409)
	_, job := job043(l, root.ID, dst)
	traffic043Set(t, l, "ops", path, job, 0, 100, 200)
	owner := l.scope
	owner.Actor = "bob"
	r, e := l.db.StartRouted(t.Context(), owner, rand.Text(), job, rand.Text(), input)
	check(t, e)
	if traffic043ReleaseID(t, l, r.ID) != dst.ID {
		t.Fatal("root")
	}
	// Already visited Map must not restart its remaining window on a different child.
	s := l.call("ops", path, obj{"action": "scanUpgrade", "job": job, "limit": 5}, 200)
	if s["blocked"] != float64(1) {
		t.Fatal(s)
	}
	for range 4 {
		l.batchTick()
	}
	for _, id := range []string{root.ID, r.ID} {
		if v := l.segmentStatus(id); v["status"] != "COMPLETED" {
			t.Fatal(v)
		}
	}
	var n int
	check(t, l.admin.QueryRow(t.Context(), `SELECT count(*) FROM wf.children c JOIN wf.runs r ON (r.tenant,r.ns,r.id)=(c.tenant,c.ns,c.child_id)
 WHERE c.tenant=$1 AND c.ns=$2 AND ((c.run_id=$3 AND r.release_id=$4) OR (c.run_id=$5 AND r.release_id=$6))`, l.scope.Tenant, l.scope.Namespace, root.ID, old.ID, r.ID, next.ID).Scan(&n))
	if n != 6 {
		t.Fatal(n)
	}
}

func TestTraffic043HTTP(t *testing.T) {
	l, _, dst, roots, path := upgrade042Setup(t, 1)
	_, job := job043(l, roots[0].ID, dst)
	traffic043Set(t, l, "ops", path, job, 0, 100, 200)
	p := l.scope
	p.Actor = "bob"
	worker := p
	worker.Pool = "echo"
	sessions := map[string]store.Principal{"user": p, "worker": worker}
	core := Traffic(l.db, sessions, FlowObjects(l.db, sessions, Handler(l.db, sessions)))
	h := MountAPI(core, nil, l.api, nil)
	send := func(token, key, extra string, want int) {
		req := httptest.NewRequest("POST", "/v1/namespaces/"+p.Namespace+"/traffic/"+job+"/executions", strings.NewReader(`{"businessKey":"abc","input":{"items":["s"]}`+extra+`}`))
		req.Header.Set("Idempotency-Key", key)
		req.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%d want %d: %s", w.Code, want, w.Body)
		}
	}
	key := rand.Text()
	send("", key, "", 401)
	send("worker", key, "", 403)
	send("user", key, `,"releaseId":"x"`, 422)
	send("user", key, "", 202)
	if _, err := l.db.Start(t.Context(), p, key, dst.ID, "abc", obj{"items": []any{"s"}}); !errors.Is(err, store.ErrReused) {
		t.Fatal(err)
	}
	l.call("ops", path, obj{"action": "abortUpgrade", "job": job}, 200)
	send("user", key, "", 202)
	send("user", rand.Text(), "", 409)
	if _, err := l.db.StartRouted(t.Context(), p, rand.Text(), job, "abc", obj{}); !errors.Is(err, kernel.ErrConflict) {
		t.Fatal(err)
	}
	l.count("traffic_start WHERE ns=$1", 1)
}

func TestTraffic043Protection(t *testing.T) {
	l, src, dst, roots, path := upgrade042Setup(t, 1)
	_, a := job043(l, roots[0].ID, dst)
	traffic043Set(t, l, "ops", path, a, 0, 50, 200)
	parent := l.mixedStart(dst, obj{"items": []any{"old"}})
	var digest string
	check(t, l.admin.QueryRow(t.Context(), "SELECT digest FROM wf.releases WHERE tenant=$1 AND ns=$2 AND graph->>'name'='forward'", l.scope.Tenant, l.scope.Namespace).Scan(&digest))
	later := l.mixedRelease(strings.Replace(map040(digest), "version: 1.0.0", "version: 1.2.0", 1))
	pathB, b := job043(l, parent.ID, later)
	l.call("ops", pathB, obj{"action": "scanUpgrade", "job": b, "limit": 1}, 200)
	drain := func(status int) { l.call("ops", pathB, obj{"action": "drainUpgrade", "job": b}, status) }
	drain(409)
	l.call("ops", pathB, obj{"action": "autoUpgrade", "job": b}, 409)
	admin := l.scope
	admin.Role = "release-admin"
	var dependency string
	check(t, l.admin.QueryRow(t.Context(), "SELECT id FROM wf.releases WHERE tenant=$1 AND ns=$2 AND digest=$3", l.scope.Tenant, l.scope.Namespace, digest).Scan(&dependency))
	for _, id := range []string{src.ID, dst.ID, dependency} {
		if e := l.db.Retire(t.Context(), admin, id, rand.Text()); !errors.Is(e, kernel.ErrConflict) {
			t.Fatal(e)
		}
	}
	l.call("ops", path, obj{"action": "stopTraffic", "job": a}, 409)
	traffic043Set(t, l, "ops", path, a, 1, 100, 200)
	l.call("ops", path, obj{"action": "autoUpgrade", "job": a}, 200)
	upgrade042CheckMigrated(t, upgrade042RunUntilFinished(t, l, path, a, 3, 12), roots)
	drain(409)
	l.call("ops", path, obj{"action": "stopTraffic", "job": a}, 200)
	if st := upgrade042Status(t, l, path, a, 1)["traffic"].(obj); st["active"] != false {
		t.Fatal(st)
	}
	if _, e := l.db.StartRouted(t.Context(), l.scope, rand.Text(), a, "fresh", obj{}); !errors.Is(e, kernel.ErrConflict) {
		t.Fatal(e)
	}
	if _, e := l.db.Start(t.Context(), l.scope, rand.Text(), src.ID, "fresh", obj{}); !errors.Is(e, kernel.ErrConflict) {
		t.Fatal(e)
	}
	drain(200)
}

// Force both orders of the race for the destination release. PostgreSQL
// must queue both contenders on this exact advisory lock before we release it.
func contend043(t *testing.T, retireFirst bool) {
	l, _, dst, roots, _ := upgrade042Setup(t, 1)
	_, job := job043(l, roots[0].ID, dst)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	tx, e := l.admin.Begin(ctx)
	check(t, e)
	defer tx.Rollback(t.Context())
	_, e = tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,1))", l.scope.Tenant+"/"+l.scope.Namespace+"/release/"+dst.ID)
	check(t, e)
	creds := store.Credentials{Token: l.sessions["ops"].Token}
	tasks := []func() error{
		func() error {
			pct := 50
			_, err := l.db.RecoverWorkflow(ctx, l.scope, creds, roots[0].ID, rand.Text(), store.RecoveryCommand{Action: "setTraffic", Job: job, Percent: &pct})
			return err
		},
		func() error {
			admin := l.scope
			admin.Role = "release-admin"
			return l.db.Retire(ctx, admin, dst.ID, rand.Text())
		},
	}
	if retireFirst {
		tasks[0], tasks[1] = tasks[1], tasks[0]
	}
	results := []chan error{make(chan error, 1), make(chan error, 1)}
	for i, run := range tasks {
		go func() { results[i] <- run() }()
		for {
			var waiting int
			check(t, tx.QueryRow(ctx, `SELECT count(*) FROM pg_locks a JOIN pg_locks b
 USING(locktype,database,classid,objid,objsubid)
 WHERE a.pid=pg_backend_pid() AND a.locktype='advisory' AND a.granted AND NOT b.granted`).Scan(&waiting))
			if waiting == i+1 {
				break
			}
			select {
			case err := <-results[i]:
				t.Fatalf("returned before contention: %v", err)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-time.After(5 * time.Millisecond):
			}
		}
	}
	check(t, tx.Commit(ctx))
	first, second := <-results[0], <-results[1]
	if first != nil || !errors.Is(second, kernel.ErrConflict) {
		t.Fatal(first, second)
	}
}

func TestTraffic043Race(t *testing.T) {
	t.Run("retire-first", func(t *testing.T) { contend043(t, true) })
	t.Run("route-first", func(t *testing.T) { contend043(t, false) })
	l, _, dst, roots, path := upgrade042Setup(t, 1)
	_, job := job043(l, roots[0].ID, dst)
	traffic043Set(t, l, "ops", path, job, 0, 50, 200)
	creds := store.Credentials{Token: l.sessions["ops"].Token}
	replies := make(chan error, 2)
	start := make(chan struct{})
	for _, pct := range []int{25, 75} {
		go func() {
			<-start
			_, err := l.db.RecoverWorkflow(t.Context(), l.scope, creds, roots[0].ID, rand.Text(), store.RecoveryCommand{Action: "setTraffic", Job: job, Revision: 1, Percent: &pct})
			replies <- err
		}()
	}
	close(start)
	a, b := <-replies, <-replies
	if !(a == nil && errors.Is(b, kernel.ErrConflict) || b == nil && errors.Is(a, kernel.ErrConflict)) {
		t.Fatal(a, b)
	}
	st := upgrade042Status(t, l, path, job, 1)["traffic"].(obj)
	if st["revision"] != float64(2) {
		t.Fatal(st)
	}
	owner := l.scope
	owner.Actor = "bob"
	for range 4 {
		_, err := l.db.StartRouted(t.Context(), owner, rand.Text(), job, "same-business", obj{"items": []any{"x"}})
		check(t, err)
	}
	l.count("traffic_start WHERE ns=$1 AND revision=2", 4)
	var buckets int
	check(t, l.admin.QueryRow(t.Context(), "SELECT count(DISTINCT bucket) FROM wf.traffic_start WHERE tenant=$1 AND ns=$2", l.scope.Tenant, l.scope.Namespace).Scan(&buckets))
	if buckets != 1 {
		t.Fatal("same key changed bucket", buckets)
	}
}

func TestTraffic043Nested(t *testing.T) {
	l := operatorLab(t)
	v2 := func(s string) string { return strings.Replace(s, "version: 1.0.0", "version: 1.1.0", 1) }
	middle := func(d string) string {
		return `apiVersion: wf/v1
kind: Workflow
namespace: lab
name: middle
version: 1.0.0
start: first
control: {version: 1, vars: {}}
data:
  text: {type: string, minLength: 1}
nodes:
- {id: first, kind: call, deadline: 5m, uses: "release:` + d + `", bind: {input: {text: $input.text}, returns: {text: {type: string, minLength: 1}}}, edges: {ok: done}}
- {id: done, kind: end, outcome: COMPLETED, edges: {}, bind: {text: $nodes.first.output.result.text}}
`
	}
	leaf := l.mixedRelease(mixedForward)
	branch := l.mixedRelease(middle(leaf.Digest))
	root := l.mixedStart(l.mixedRelease(map040(branch.Digest)), obj{"items": []any{"old"}})
	// A valid typed parent and middle with a different leaf identity must fail.
	badLeaf := l.mixedRelease(strings.Replace(v2(mixedForward), "name: forward", "name: other", 1))
	badBranch := l.mixedRelease(v2(middle(badLeaf.Digest)))
	path, bad := job043(l, root.ID, l.mixedRelease(v2(map040(badBranch.Digest))))
	traffic043Set(t, l, "ops", path, bad, 0, 100, 409)
	updated := l.mixedRelease(v2(mixedForward))
	next := l.mixedRelease(v2(middle(updated.Digest)))
	_, job := job043(l, root.ID, l.mixedRelease(v2(map040(next.Digest))))
	if got := traffic043Set(t, l, "ops", path, job, 0, 100, 200); got["dependencies"] != float64(2) {
		t.Fatal(got)
	}
	user := l.scope
	user.Actor = "bob"
	_, e := l.db.StartRouted(t.Context(), user, rand.Text(), job, "new", obj{"items": []any{"new"}})
	check(t, e)
	for _, id := range []string{leaf.ID, branch.ID, updated.ID, next.ID} {
		traffic043RunCountByRelease(t, l, id, 1)
	}
	traffic043RunCountByRelease(t, l, badLeaf.ID, 0)
}
