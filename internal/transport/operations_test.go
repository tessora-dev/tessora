package transport

import (
	"bytes"
	"crypto/rand"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"example.com/tessora/examples/erp"
	procurementpack "example.com/tessora/examples/procurement/pack"
	"example.com/tessora/examples/procurement/storage"
	"example.com/tessora/internal/bpm"
	"example.com/tessora/internal/compiler"
	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/store"
)

func TestT36(t *testing.T) {
	p := newPurchase(t)
	t.Logf("binarySHA256=%s", buildDigest(t))
	ctx := t.Context()
	cid := os.Getenv("TESSORA_TEST_PG_CONTAINER")
	if len(cid) != 64 {
		t.Fatal("need disposable postgres container")
	}
	p.order()
	source := p.scope
	source.Actor = "shipment"
	source.Role = "signal"
	f := store.Signal{EventID: rand.Text(), CaseID: p.id, Revision: 1, Correlation: "poId", Reference: p.state["poId"].(string)}
	f.Payload.Receipt = "delivered"
	_, err := p.db.Signal(ctx, source, f)
	check(t, err)
	p.act("bob", "receive", "", 200)
	p.act("bob", "accept", "", 200)
	p.act("it", "accept", "", 200)
	p.act("carol", "approve", "", 200)
	p.act("carol", "pay", "", 200)
	// Keep an unrelated active worker lease in the snapshot.
	plan, err := compiler.Child(p.scope.Namespace, "lab.echo@1.0.0")
	check(t, err)
	rel, err := p.db.Publish(ctx, p.scope, rand.Text(), plan.Graph(), plan.LockDigest())
	check(t, err)
	run, err := p.db.Start(ctx, p.scope, rand.Text(), rel.ID, rand.Text(), obj{"text": "sample"})
	check(t, err)
	var task, dispatch string
	check(t, p.admin.QueryRow(ctx, "SELECT id,dispatch_id FROM wf.tasks WHERE ns=$1 AND run_id=$2", p.scope.Namespace, run.ID).Scan(&task, &dispatch))
	worker := p.scope
	worker.Pool = "echo"
	worker.Actor = "worker-echo"
	lease, err := p.db.Claim(ctx, worker, rand.Text(), task, dispatch)
	check(t, err)
	backup := time.Now()
	dump, err := exec.CommandContext(ctx, "docker", "exec", cid, "pg_dump", "-U", "postgres", "-Fc", "postgres").Output()
	check(t, err)
	p.step("PAID")
	receipt := p.state["receipt"]
	if receipt == nil {
		t.Fatal("missing original receipt")
	}
	start := time.Now()
	operator := p.scope
	operator.Role = "recovery"
	operator.Actor = "restore"
	epoch := rand.Text()
	check(t, p.db.Fence(ctx, operator, epoch))
	rpo := time.Since(backup)
	blocked := func() {
		if err := p.db.ProcessEffect(ctx, p.scope); !errors.Is(err, store.ErrDenied) {
			t.Fatalf("writer not fenced: %v", err)
		}
	}
	blocked()
	name := "restore" + strings.ToLower(rand.Text())
	check(t, exec.CommandContext(ctx, "docker", "exec", cid, "createdb", "-U", "postgres", name).Run())
	restore := exec.CommandContext(ctx, "docker", "exec", "-i", cid, "pg_restore", "--exit-on-error", "-U", "postgres", "-d", name)
	restore.Stdin = bytes.NewReader(dump)
	check(t, restore.Run())
	newPool := func(env string) *pgxpool.Pool {
		cfg, e := pgxpool.ParseConfig(os.Getenv(env))
		check(t, e)
		cfg.ConnConfig.Database = name
		pool, e := pgxpool.NewWithConfig(ctx, cfg)
		check(t, e)
		t.Cleanup(pool.Close)
		return pool
	}
	p.db.Pool = newPool("TESSORA_TEST_DATABASE")
	p.admin = newPool("TESSORA_TEST_ADMIN")
	p.db.Application.(storage.Adapter).Provider.(*erp.Fixture).AfterCommit = func() { t.Error("repeated provider submission") }
	p.api = AccessHandler(p.db, p.scope, nil)
	p.count("effects WHERE ns=$1 AND kind='pay' AND state='PREPARED'", 1)
	check(t, p.db.Fence(ctx, operator, epoch))
	blocked()
	check(t, p.db.Quarantine(ctx, operator, epoch))
	check(t, p.db.Quarantine(ctx, operator, epoch))
	p.count("attempts WHERE ns=$1 AND disposition='FENCED'", 1)
	p.count("grants WHERE ns=$1 AND revoked_at IS NULL", 0)
	if _, e := p.db.Renew(ctx, worker, rand.Text(), task, lease.Attempt, lease.Epoch); !errors.Is(e, store.ErrDenied) {
		t.Fatal("restored lease was renewable", e)
	}
	if _, e := p.db.Take(ctx, p.scope); !errors.Is(e, store.ErrDenied) {
		t.Fatal("restored outbox was live", e)
	}
	p.count("artifacts WHERE ns=$1 AND status='COMMITTED'", 1)
	check(t, p.db.VerifyArtifacts(ctx, operator, epoch))
	if _, e := p.db.History(ctx, p.scope, run.ID); e != nil {
		t.Fatal(e)
	}
	p.call("may", p.path, nil, 401)
	p.fresh("may")
	p.refresh("UNKNOWN_OUTCOME")
	rto := time.Since(start)
	incident := p.state["incidentId"]
	if incident == nil || rpo > 5*time.Minute || rto > time.Hour {
		t.Fatal("restore objective missed", rpo, rto)
	}
	p.fresh("carol")
	p.act("carol", "pay", "", 403)
	if !errors.Is(p.db.VerifyLedger(ctx, operator, epoch), store.ErrEvidence) {
		t.Fatal("unresolved payment overlooked")
	}
	p.fresh("audit")
	p.act("audit", "resolve", "", 200)
	p.refresh("PAID")
	blocked()
	n, err := p.db.Application.(storage.Adapter).Provider.(*erp.Fixture).Count("pay")
	check(t, err)
	if n != 1 || receipt != p.state["receipt"] {
		t.Fatal("provider receipt mismatch")
	}
	p.count("effects WHERE ns=$1 AND kind='pay' AND state='CONFIRMED'", 1)
	check(t, p.db.VerifyLedger(ctx, operator, epoch))
	// Commit another fixture operation outside the restored DB. No matching
	// local intent exists. Checking only known keys would miss this record.
	provider := erp.Fixture{Dir: p.dir}
	var other erp.Intent
	check(t, p.admin.QueryRow(ctx, "SELECT intent FROM wf.effects WHERE ns=$1 AND kind='order'", p.scope.Namespace).Scan(&other))
	other.Key = strings.Repeat("a", 64)
	_, err = provider.Submit(other)
	check(t, err)
	if !errors.Is(p.db.VerifyLedger(ctx, operator, epoch), store.ErrEvidence) {
		t.Fatal("unmatched post-backup record overlooked")
	}
	blocked()
	var event string
	check(t, p.admin.QueryRow(ctx, "SELECT id FROM wf.purchase_event WHERE ns=$1 AND action='resolve'", p.scope.Namespace).Scan(&event))
	t.Logf("T36 epoch=%s incident=%s resolve=%s backup_age=%s read_RTO=%s provider_payments=%d", epoch, incident, event, rpo, rto, n)
}

func TestT37(t *testing.T) {
	l := evidenceLab(t)
	t.Logf("binarySHA256=%s", buildDigest(t))
	ctx := t.Context()
	in := l.caseInput()
	nodes := strings.Split(waiting, "- {id: review")[0] + "- {id: review, kind: end, outcome: COMPLETED, edges: {}}\n"
	run := l.startFlow(nodes, in)
	if run.Status != "WAITING" {
		t.Fatal(run.Status)
	}
	var old store.Release
	query := "SELECT r.release_id,s.digest FROM wf.runs r JOIN wf.releases s ON (r.tenant,r.ns,r.release_id)=(s.tenant,s.ns,s.id) WHERE r.ns=$1 AND r.id=$2"
	check(t, l.admin.QueryRow(ctx, query, l.scope.Namespace, run.ID).Scan(&old.ID, &old.Digest))
	admin := l.scope
	admin.Role = "release-admin"
	check(t, l.db.Retire(ctx, admin, old.ID, rand.Text()))
	_, err := l.db.Start(ctx, l.scope, rand.Text(), old.ID, rand.Text(), in)
	if !errors.Is(err, kernel.ErrConflict) {
		t.Fatalf("retired start: %v", err)
	}
	src := []byte("apiVersion: wf/v1\nkind: Workflow\nname: flow\nversion: 2.0.0\nnamespace: '" + l.scope.Namespace + "'\nstart: first\nnodes:\n" + strings.Replace(nodes, "COMPLETED", "REJECTED", 1))
	plan, err := l.db.Pack.Compile(src)
	check(t, err)
	next, err := l.db.Publish(ctx, l.scope, rand.Text(), src, plan.LockDigest())
	check(t, err)
	if old.Digest == next.Digest {
		t.Fatal("identical releases")
	}
	event := rand.Text()
	child := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestRollChild$")
	child.Env = append(os.Environ(), "ROLL_NS="+l.scope.Namespace, "ROLL_CASE="+in["caseId"].(string), "ROLL_EVENT="+event)
	if out, err := child.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	var current store.Release
	check(t, l.admin.QueryRow(ctx, query, l.scope.Namespace, run.ID).Scan(&current.ID, &current.Digest))
	if current != old {
		t.Fatal("run silently upgraded")
	}
	l.count("runs WHERE ns=$1 AND state='COMPLETED'", 1)
	t.Logf("T37 run=%s signal=%s retired=%s new=%s", run.ID, event, old.Digest, next.Digest)
}

func TestRollChild(t *testing.T) {
	ns := os.Getenv("ROLL_NS")
	if ns == "" {
		t.Skip("subprocess only")
	}
	pool, err := pgxpool.New(t.Context(), os.Getenv("TESSORA_TEST_DATABASE"))
	check(t, err)
	defer pool.Close()
	app, err := procurementpack.New()
	check(t, err)
	db := bpm.Install(store.Store{Pack: app, Pool: pool, ID: rand.Text, Now: func() time.Time { return time.Now().Add(30 * 24 * time.Hour) }})
	source := store.Principal{Tenant: "acme", Namespace: ns, Actor: "shipment", Role: "signal"}
	f := store.Signal{EventID: os.Getenv("ROLL_EVENT"), CaseID: os.Getenv("ROLL_CASE"), Revision: 1, Correlation: "poId", Reference: "order"}
	f.Payload.Receipt = "sealed"
	_, err = db.Signal(t.Context(), source, f)
	check(t, err)
}
