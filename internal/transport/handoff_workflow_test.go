package transport

import (
	"crypto/rand"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	procurementpack "example.com/tessora/examples/procurement/pack"
	"example.com/tessora/internal/blob"
	"example.com/tessora/internal/domainpack"
	"example.com/tessora/internal/store"
	"example.com/tessora/sdk/go/pack"
)

func TestHandoffWorkflow(t *testing.T) {
	x := transfer(t)
	src := x.create("people")
	var e error
	src.Pack, e = procurementpack.New()
	check(t, e)
	src.Objects, e = blob.Open(x.ctx, os.Getenv("TESSORA_TEST_S3"), "tessora", os.Getenv("TESSORA_TEST_S3_SECRET"), false)
	check(t, e)
	l := &lab{t: t, db: src, scope: store.Principal{Tenant: "handoff", Namespace: "lab", Actor: "kernel"}, now: time.Now().UTC().Truncate(time.Second), sessions: map[string]store.Session{}, admin: x.pool("people", "ADMIN")}
	l.db.Pool = x.pool("people", "DATABASE")
	l.api = AccessHandler(l.db, l.scope, nil)
	for actor, role := range map[string]string{"bob": "manager", "john": "manager", "peter": "buyer"} {
		l.exec("INSERT INTO wf.member(tenant,ns,actor,issuer,subject,role,manager,unit) VALUES('handoff',$1,$2,'https://test.invalid',$2,$3,'john','sales')", actor, role)
		l.fresh(actor)
	}
	l.exec("INSERT INTO wf.authority VALUES('handoff',$1,'mandate','john','approve','sales',3000000,'TWD',$2,$3,'director',1)", l.now.Add(-time.Hour), l.now.Add(time.Hour))
	l.failedRun("unknown")
	leaf, e := l.publishChild(strings.ReplaceAll(reviewNode, "review", "first"))
	check(t, e)
	mid, e := l.publishChild(strings.Replace(callRelease(leaf.Digest), "1h", "3h", 1))
	check(t, e)
	l.startFlow(strings.Replace(callRelease(mid.Digest), "1h", "5m", 1), l.caseInput())
	var child string
	check(t, l.admin.QueryRow(x.ctx, "SELECT run_id FROM wf.human_task WHERE ns=$1", l.scope.Namespace).Scan(&child))
	in := l.caseInput()
	root := l.startFlow(strings.Replace(parallelReview, "quorum:2", "all", 1), in)
	paths := []string{l.path(child), l.path(root.ID)}
	l.count("runs WHERE ns=$1 AND state='WAITING'", 3)
	l.count("runs WHERE ns=$1 AND state='INCIDENT'", 1)
	digest, e := src.PureCheckpoint(x.ctx, x.p, "approval", "")
	check(t, e)
	if _, err := l.db.NewSession(x.ctx, l.scope, "https://test.invalid", "john", l.now.Add(time.Hour)); !errors.Is(err, store.ErrDenied) {
		t.Fatal("sealed login", err)
	}
	if err := l.db.BeginLogin(x.ctx, l.scope, "blocked", store.Login{}); !errors.Is(err, store.ErrDenied) {
		t.Fatal("sealed login attempt", err)
	}
	dst := x.copy("people", "people_copy")
	dst.Pack = src.Pack
	if _, e = dst.PureCheckpoint(x.ctx, x.p, "approval", digest); !errors.Is(e, store.ErrStorage) {
		t.Fatal("missing evidence reader", e)
	}
	dst.Objects = src.Objects
	_, e = dst.PureCheckpoint(x.ctx, x.p, "approval", digest)
	check(t, e)
	l.db.Pool = x.pool("people_copy", "DATABASE")
	l.admin = x.pool("people_copy", "ADMIN")
	l.api = AccessHandler(l.db, l.scope, nil)
	l.call("john", paths[0], nil, 401)
	l.fresh("john")
	for _, path := range paths {
		l.call("john", path+"/decisions", decision(l.call("john", path, nil, 200)), 200)
	}
	l.sendReceipt(in)
	worker, f := l.claimEcho("")
	f.Payload = obj{"text": "hello"}
	check(t, l.db.Apply(x.ctx, worker, rand.Text(), f))
	for range 4 {
		check(t, l.db.Tick(x.ctx, l.scope))
	}
	l.count("runs WHERE ns=$1 AND state='COMPLETED'", 4)
	l.count("history WHERE ns=$1 AND event_type='JOIN_RELEASED'", 1)
	l.count("runs WHERE ns=$1 AND state='INCIDENT'", 1)
	l.count("attempts WHERE ns=$1 AND disposition='unknown'", 1)
	l.count("attempts WHERE ns=$1", 2)
	l.count("timers WHERE ns=$1 AND NOT cancelled AND fired_at IS NULL", 0)
}

func TestHandoffIndependentPack(t *testing.T) {
	x := transfer(t)
	src := x.create("inspection")
	root := filepath.Join(t.TempDir(), "module")
	build := exec.CommandContext(x.ctx, "sh", "tests/independent-pack.sh", root)
	build.Dir = "../.."
	if out, e := build.CombinedOutput(); e != nil {
		t.Fatalf("pack: %v %.300s", e, out)
	}
	raw, e := os.ReadFile(filepath.Join(root, "pack.json"))
	check(t, e)
	src.PackCatalog, e = domainpack.FromBundle(raw, pack.Pin(raw))
	check(t, e)
	src.Pack, e = src.PackCatalog.Load("inspection")
	check(t, e)
	p := store.Principal{Tenant: "handoff", Namespace: "lab", Actor: "kernel"}
	db := src
	db.Pool = x.pool("inspection", "DATABASE")
	check(t, db.AdoptPack(x.ctx, p))
	graph, e := os.ReadFile("../../examples/inspection/check.yaml")
	check(t, e)
	plan, e := db.Pack.Compile(graph)
	check(t, e)
	rel, e := db.Publish(x.ctx, p, rand.Text(), graph, plan.LockDigest())
	check(t, e)
	r, e := db.Start(x.ctx, p, rand.Text(), rel.ID, rand.Text(), obj{"asset": "A", "defect": true})
	check(t, e)
	worker := p
	worker.Actor = "inspector"
	worker.Pool = db.Pack.Pool("inspection.check@1.0.0")
	claim := func(name string) store.Result {
		var f store.Result
		f.Run = r.ID
		check(t, x.pool(name, "ADMIN").QueryRow(x.ctx, "SELECT id,dispatch_id FROM wf.tasks WHERE run_id=$1", r.ID).Scan(&f.Task, &f.Dispatch))
		lease, e := db.Claim(x.ctx, worker, rand.Text(), f.Task, f.Dispatch)
		check(t, e)
		f.Epoch = lease.Epoch
		f.Attempt = lease.Attempt
		f.Status = "success"
		f.Payload = obj{"asset": "A", "hold": true}
		return f
	}
	old := claim("inspection")
	digest, e := src.PureCheckpoint(x.ctx, x.p, "pack", "")
	check(t, e)
	dst := x.copy("inspection", "inspection_copy")
	if _, e = dst.PureCheckpoint(x.ctx, x.p, "pack", digest); e == nil {
		t.Fatal("missing reader accepted")
	}
	dst.PackCatalog, dst.Pack = src.PackCatalog, src.Pack
	_, e = dst.PureCheckpoint(x.ctx, x.p, "pack", digest)
	check(t, e)
	db.Pool = x.pool("inspection_copy", "DATABASE")
	f := claim("inspection_copy")
	if f.Epoch != old.Epoch+1 || f.Task != old.Task || f.Dispatch == old.Dispatch {
		t.Fatal("replacement lease")
	}
	if e = db.Apply(x.ctx, worker, rand.Text(), old); !errors.Is(e, store.ErrStale) {
		t.Fatal("old worker", e)
	}
	check(t, db.Apply(x.ctx, worker, rand.Text(), f))
	l := lab{t: t, scope: p, admin: x.pool("inspection_copy", "ADMIN")}
	l.count("attempts WHERE ns=$1 AND disposition='FENCED'", 1)
	l.count("runs WHERE ns=$1 AND state='COMPLETED' AND snapshot->'Summary'->>'hold'='true'", 1)
}
