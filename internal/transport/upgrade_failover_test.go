package transport

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"os/exec"
	"testing"
	"time"

	procurementpack "example.com/tessora/examples/procurement/pack"
	"example.com/tessora/internal/bpm"
	"example.com/tessora/internal/store"
	"github.com/jackc/pgx/v5/pgxpool"
)

func approve042(t *testing.T, l *lab, path string, dst store.Release) string {
	t.Helper()
	job := l.call("ops", path, obj{"action": "planUpgrade", "release": dst.ID, "reference": "OPS-42"}, 200)["job"].(string)
	l.call("ops", path, obj{"action": "autoUpgrade", "job": job}, 200)
	return job
}
func TestUpgrade042Crash(t *testing.T) {
	if ns := os.Getenv("TESSORA_AUTO_CRASH_NS"); ns != "" {
		cfg, e := pgxpool.ParseConfig(os.Getenv("TESSORA_TEST_DATABASE"))
		check(t, e)
		cfg.ConnConfig.Tracer = &barrierCrash{}
		pool, e := pgxpool.NewWithConfig(t.Context(), cfg)
		check(t, e)
		defer pool.Close()
		pack, e := procurementpack.New()
		check(t, e)
		db := bpm.Install(store.Store{Pool: pool, Pack: pack, ID: rand.Text, WorkflowRecovery: true})
		_, e = db.StepUpgrade(t.Context(), store.Principal{Tenant: "acme", Namespace: ns, Actor: "kernel"}, 2)
		t.Fatal("missed crash", e)
	}
	l, _, dst, roots, path := upgrade042Setup(t, 3)
	job := approve042(t, l, path, dst)
	// Lose the first committed batch's reply. Kill its replacement after
	// writing successors but before committing. A fresh claim must suffice.
	checkStep042(t, l, 1, true)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestUpgrade042Crash$")
	cmd.Env = []string{"TESSORA_AUTO_CRASH_NS=" + l.scope.Namespace, "TESSORA_TEST_DATABASE=" + os.Getenv("TESSORA_TEST_DATABASE")}
	var exit *exec.ExitError
	if e := cmd.Run(); !errors.As(e, &exit) || exit.ExitCode() != 77 {
		t.Fatalf("unexpected exit %v", e)
	}
	l.count("upgrade_auto WHERE ns=$1 AND batches=1 AND moves=1", 1)
	l.count("history WHERE ns=$1 AND event_type='SEGMENT_CLOSED'", 1)
	upgrade042CheckMigrated(t, upgrade042RunUntilFinished(t, l, path, job, 3, 16), roots)
	l.count("upgrade_log WHERE ns=$1 AND result='migrated'", 3)
}
func checkStep042(t *testing.T, l *lab, limit int, want bool) {
	t.Helper()
	got, e := l.db.StepUpgrade(t.Context(), l.scope, limit)
	check(t, e)
	if got != want {
		t.Fatalf("step worked=%v want %v", got, want)
	}
}
func TestUpgrade042Revoked(t *testing.T) {
	l, _, dst, _, path := upgrade042Setup(t, 3)
	job := approve042(t, l, path, dst)
	l.call("ops", path, obj{"action": "advanceUpgrade", "limit": 1, "job": job}, 409)
	other := l.scope
	other.Tenant = "other"
	if worked, e := l.db.StepUpgrade(t.Context(), other, 1); worked || e != nil {
		t.Fatal(worked, e)
	}
	l.exec("UPDATE wf.member SET active=false WHERE ns=$1 AND actor='ops'")
	l.exec("UPDATE wf.member SET active=true WHERE ns=$1 AND actor='ops'")
	checkStep042(t, l, 1, true)
	checkStep042(t, l, 1, false)
	l.count("upgrade_auto WHERE ns=$1 AND reason='operator_revoked' AND NOT isfinite(due_at)", 1)
	l.count("upgrade_job WHERE ns=$1 AND phase='paused'", 1)
	l.count("history WHERE ns=$1 AND event_type='SEGMENT_CLOSED'", 0)
}
func TestUpgrade042Locked(t *testing.T) {
	l, _, dst, roots, path := upgrade042Setup(t, 3)
	job := approve042(t, l, path, dst)
	tx, e := l.admin.Begin(t.Context())
	check(t, e)
	defer tx.Rollback(t.Context())
	_, e = tx.Exec(t.Context(), "SELECT id FROM wf.runs WHERE ns=$1 AND id=$2 FOR UPDATE", l.scope.Namespace, roots[0].ID)
	check(t, e)
	checkStep042(t, l, 3, true)
	l.count("upgrade_auto WHERE ns=$1 AND moves=2", 1)
	checkStep042(t, l, 3, true)
	l.count("upgrade_auto WHERE ns=$1 AND reason='waiting' AND failures=1 AND isfinite(due_at)", 1)
	check(t, tx.Rollback(t.Context()))
	// Restart the poller with no in-memory progress.
	l.exec("UPDATE wf.upgrade_auto SET due_at=clock_timestamp() WHERE ns=$1")
	upgrade042CheckMigrated(t, upgrade042RunUntilFinished(t, l, path, job, 3, 16), roots)
}

func TestUpgrade042Preflight(t *testing.T) {
	l, src, dst, roots, path := upgrade042Setup(t, 9)
	job := approve042(t, l, path, dst)
	st := upgrade042Status(t, l, path, job, 9)
	if st["phase"] != "planned" {
		t.Fatal("premature drain", st)
	}
	competing := l.call("ops", path, obj{"action": "planUpgrade", "release": dst.ID, "reference": "OPS-43"}, 200)["job"]
	l.call("ops", path, obj{"action": "autoUpgrade", "job": competing}, 409)
	l.call("ops", path, obj{"action": "scanUpgrade", "job": competing, "limit": 16}, 200)
	l.call("ops", path, obj{"action": "drainUpgrade", "job": competing}, 409)
	// Admission remains open during preflight. A new root cannot escape the roster.
	roots = append(roots, l.mixedStart(src, obj{"items": []any{"a", "b", "c"}}))
	checkStep042(t, l, 1, true)
	st = upgrade042Status(t, l, path, job, 10)
	if st["phase"] != "draining" || st["totals"].(obj)["pending"] != float64(1) {
		t.Fatal(st)
	}
	upgrade042CheckMigrated(t, upgrade042RunUntilFinished(t, l, path, job, 10, 20), roots)
}

// The first tenant cannot acquire its pack-reader lock. Another tenant
// must migrate through the public loop without waiting for that lock.
func TestUpgrade042Tenants(t *testing.T) {
	l, _, dst, _, path := upgrade042Setup(t, 1)
	approve042(t, l, path, dst)
	second := operatorLab(t)
	second.scope.Tenant = "beta"
	second.exec("INSERT INTO wf.member(tenant,ns,actor,issuer,subject,role,unit) VALUES('beta',$1,'ops','https://test.invalid','ops','workflow-operator','sales')")
	s, e := second.db.NewSession(t.Context(), second.scope, "https://test.invalid", "ops", second.now.Add(time.Hour))
	check(t, e)
	second.sessions["ops"] = s
	second.api = AccessHandler(second.db, second.scope, nil)
	old, next := second.upgradePair(map040(second.mixedRelease(mixedForward).Digest))
	root := second.mixedStart(old, obj{"items": []any{"one", "two", "three"}})
	target := "registry/runs/" + root.ID + "/recovery"
	job := approve042(t, second, target, next)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	lock, e := l.admin.Begin(ctx)
	check(t, e)
	defer lock.Rollback(t.Context())
	_, e = lock.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,1))", "acme/"+l.scope.Namespace+"/pack-reader")
	check(t, e)
	done := make(chan struct{}, 2)
	run := func(b *lab) {
		defer func() { done <- struct{}{} }()
		RunUpgrades(ctx, func(step context.Context, n int) (bool, error) { return b.db.StepUpgrade(step, b.scope, n) })
	}
	go run(l)
	defer func() { cancel(); <-done }()
	for {
		var blocked bool
		check(t, l.admin.QueryRow(ctx, "SELECT EXISTS(SELECT FROM pg_stat_activity WHERE $1=ANY(pg_blocking_pids(pid)))", int32(lock.Conn().PgConn().PID())).Scan(&blocked))
		if blocked {
			break
		}
		time.Sleep(time.Millisecond * 5)
	}
	go run(second)
	defer func() { cancel(); <-done }()
	for {
		var phase string
		check(t, l.admin.QueryRow(ctx, "SELECT phase FROM wf.upgrade_job WHERE tenant='beta' AND ns=$1 AND id=$2", second.scope.Namespace, job).Scan(&phase))
		if phase == "finished" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	l.count("upgrade_auto WHERE ns=$1 AND batches=0", 1)
	second.count("upgrade_auto WHERE ns=$1 AND moves=1", 1)
}

func TestUpgrade042Takeover(t *testing.T) {
	l, src, dst, roots, path := upgrade042Setup(t, 2)
	job := approve042(t, l, path, dst)
	checkStep042(t, l, 1, true)
	l.exec("UPDATE wf.member SET active=false WHERE ns=$1 AND actor='ops'")
	checkStep042(t, l, 1, true)
	l.exec("UPDATE wf.member SET role='workflow-operator' WHERE ns=$1 AND actor='john'")
	session, e := l.db.NewSession(t.Context(), l.scope, "https://test.invalid", "john", l.now.Add(time.Hour))
	check(t, e)
	l.sessions["john"] = session
	act := func(name string, code int) { t.Helper(); l.call("john", path, obj{"action": name, "job": job}, code) }
	act("resumeUpgrade", 409)
	act("takeOverUpgrade", 200)
	act("takeOverUpgrade", 409)
	act("resumeUpgrade", 200)
	checkStep042(t, l, 1, false)
	if _, e = l.db.Start(t.Context(), l.scope, rand.Text(), src.ID, rand.Text(), obj{"items": []any{"no"}}); e == nil {
		t.Fatal("lost drain")
	}
	l.call("john", path, obj{"action": "advanceUpgrade", "limit": 2, "job": job}, 200)
	act("finishUpgrade", 200)
	upgrade042CheckMigrated(t, l.call("john", path, obj{"action": "upgradeStatus", "limit": 2, "job": job}, 200), roots)
	l.count("upgrade_log WHERE ns=$1 AND action='takeOverUpgrade' AND actor='john'", 1)
	l.count("upgrade_log WHERE ns=$1 AND action='autoAdvance' AND actor='ops'", 1)
}
func TestUpgrade042Backoff(t *testing.T) {
	l, _, dst, roots, path := upgrade042Setup(t, 2)
	job := approve042(t, l, path, dst)
	tx, e := l.admin.Begin(t.Context())
	check(t, e)
	defer tx.Rollback(t.Context())
	_, e = tx.Exec(t.Context(), "SELECT actor FROM wf.member WHERE ns=$1 AND actor='ops' FOR UPDATE", l.scope.Namespace)
	check(t, e)
	if _, e = l.db.StepUpgrade(t.Context(), l.scope, 2); e == nil {
		t.Fatal("expected membership lock timeout")
	}
	l.count("upgrade_auto WHERE ns=$1 AND reason='batch_error' AND failures=1", 1)
	l.count("upgrade_log WHERE ns=$1 AND result='batch_error'", 1)
	check(t, tx.Rollback(t.Context()))
	tx, e = l.admin.Begin(t.Context())
	check(t, e)
	defer tx.Rollback(t.Context())
	_, e = tx.Exec(t.Context(), "SELECT id FROM wf.timers WHERE ns=$1 AND run_id=$2 FOR UPDATE", l.scope.Namespace, roots[0].ID)
	check(t, e)
	l.exec("UPDATE wf.upgrade_auto SET due_at=clock_timestamp() WHERE ns=$1")
	checkStep042(t, l, 2, true)
	l.count("upgrade_item WHERE ns=$1 AND result='blocked' AND issues=ARRAY['lock_timeout']", 1)
	l.count("upgrade_item WHERE ns=$1 AND result='migrated'", 1)
	check(t, tx.Rollback(t.Context()))
	upgrade042CheckMigrated(t, upgrade042RunUntilFinished(t, l, path, job, 2, 12), roots)
}
