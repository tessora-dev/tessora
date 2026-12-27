package transport

import (
	"testing"
	"time"

	"example.com/tessora/internal/store"
)

func TestSweepRetention(t *testing.T) {
	l := accessLab(t)
	ctx := t.Context()
	// Real rows for a live timer and a live attempt, including matching generations.
	leaf, e := l.publishChild(immediateChild)
	check(t, e)
	l.startFlow(windowFlow(leaf.Digest), obj{"items": []any{obj{"text": "ok"}}})
	l.startFlow(undoChild, obj{"text": "sample"})
	_, f := l.claimEcho("sample")
	old := l.now.Add(-25 * time.Hour)
	l.exec(`INSERT INTO wf.sweep_retry SELECT t.tenant,t.ns,'timer',t.id,r.revision,7,$2 FROM wf.timers t JOIN wf.runs r ON (r.tenant,r.ns,r.id)=(t.tenant,t.ns,t.run_id) WHERE t.ns=$1 AND NOT t.cancelled AND t.fired_at IS NULL`, old)
	l.exec(`INSERT INTO wf.sweep_retry SELECT tenant,ns,'lease',id,epoch,7,$2 FROM wf.tasks WHERE ns=$1 AND id=$3`, old, f.Task)
	l.count("sweep_retry WHERE ns=$1 AND failures=7", 2)
	l.exec(`INSERT INTO wf.sweep_retry SELECT 'acme',$1,'timer','obsolete-'||n,1,3,$2 FROM generate_series(1,80) n`, old.Add(time.Minute))
	l.exec(`INSERT INTO wf.sweep_retry VALUES('acme',$1,'timer','recent',1,1,$2),('other',$1,'timer','foreign',1,1,$3)`, l.now, old)
	var cursor store.RetryCursor
	worker := l.scope
	worker.Pool = "echo"
	if _, err := l.db.PruneRetries(ctx, worker, &cursor); err != store.ErrDenied {
		t.Fatal(err)
	}
	for _, want := range []int{62, 18, 0} {
		n, err := l.db.PruneRetries(ctx, l.scope, &cursor)
		check(t, err)
		if n != want {
			t.Fatalf("pruned %d want %d", n, want)
		}
	}
	l.count("sweep_retry WHERE ns=$1", 4)
	l.count("sweep_retry WHERE ns=$1 AND failures=7", 2)
	l.count("sweep_retry WHERE ns=$1 AND item IN ('recent','foreign')", 2)
	l.exec("UPDATE wf.tasks SET epoch=epoch+1 WHERE ns=$1 AND id=$2", f.Task)
	l.exec("UPDATE wf.runs SET revision=revision+1 WHERE ns=$1 AND state='WAITING'")
	// A concurrent backoff refresh must neither block the page nor be deleted.
	tx, err := l.admin.Begin(ctx)
	check(t, err)
	defer tx.Rollback(ctx)
	_, err = tx.Exec(ctx, "UPDATE wf.sweep_retry SET generation=generation+1,retry_at=$2 WHERE ns=$1 AND lane='lease'", l.scope.Namespace, l.now)
	check(t, err)
	n, err := l.db.PruneRetries(ctx, l.scope, &cursor)
	check(t, err)
	if n != 1 {
		t.Fatal(n)
	}
	check(t, tx.Commit(ctx))
	n, err = l.db.PruneRetries(ctx, l.scope, &cursor)
	check(t, err)
	if n != 0 {
		t.Fatal(n)
	}
	l.count("sweep_retry WHERE ns=$1 AND lane='lease'", 1)
	l.count("sweep_retry WHERE ns=$1 AND item IN ('recent','foreign')", 2)
}
