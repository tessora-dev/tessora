package transport

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"example.com/tessora/internal/store"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

func (l *lab) chainTrace(id string, status int) obj {
	l.t.Helper()
	return l.call("ops", "registry/runs/"+id+"/recovery", obj{"action": "trace"}, status)
}
func retentionBody(trace obj, keep int) obj {
	return obj{"action": "compact", "target": trace["fingerprint"], "revision": trace["revision"], "keep": keep, "reason": "history_limit", "reference": "OPS-28"}
}
func (l *lab) chainFixture() (string, string, string) {
	l.t.Helper()
	root := l.startBatch("first-secret", "two", "three", "four", "five").ID
	l.applyItem("two", "success")
	l.applyItem("first-secret", "success")
	mid := l.cutBatch(root, 200)["next"].(string)
	l.batchTick()
	l.applyItem("three", "success")
	l.applyItem("four", "success")
	tail := l.cutBatch(mid, 200)["next"].(string)
	return root, mid, tail
}
func (l *lab) finishChain(tail string) {
	l.batchTick()
	l.applyItem("five", "success")
	l.batchTick()
	l.checkBatch(tail, "first-secret", "two", "three", "four", "five")
}
func (l *lab) chainImages() string {
	var s string
	check(l.t, l.admin.QueryRow(l.t.Context(), "SELECT jsonb_object_agg(id,snapshot)::text FROM wf.runs WHERE ns=$1", l.scope.Namespace).Scan(&s))
	return s
}
func TestChainRetention(t *testing.T) {
	l := operatorLab(t)
	root, mid, tail := l.chainFixture()
	path := "registry/runs/" + tail + "/recovery"
	active := l.chainTrace(mid, 200)
	if active["root"] != root || active["latest"] != tail || active["status"] != "WAITING" {
		t.Fatal(active)
	}
	l.call("ops", path, retentionBody(active, 0), 409)
	l.finishChain(tail)
	trace := l.chainTrace(root, 200)
	if !reflect.DeepEqual(trace, l.chainTrace(mid, 200)) || !reflect.DeepEqual(trace, l.chainTrace(tail, 200)) {
		t.Fatal("anchor-dependent trace")
	}
	rows := trace["segments"].([]any)
	raw, _ := json.Marshal(trace)
	if len(rows) != 3 || rows[0].(obj)["completedChildren"] != float64(3) || rows[2].(obj)["children"] != float64(1) || rows[1].(obj)["carried"] != float64(2) || rows[2].(obj)["carried"] != float64(4) || strings.Contains(string(raw), "first-secret") {
		t.Fatal(trace)
	}
	before := l.chainImages()
	events, err := l.db.History(t.Context(), l.scope, root)
	check(t, err)
	l.call("ops", path, retentionBody(active, 0), 409)
	result := l.call("ops", path, retentionBody(trace, 1), 200)
	if result["compacted"] != float64(1) || len(l.chainImages()) >= len(before) {
		t.Fatal(result)
	}
	l.count("runs WHERE ns=$1 AND snapshot ? 'HistoryRef'", 1)
	if l.segmentStatus(root)["next"] != mid {
		t.Fatal("status lost predecessor")
	}
	check(t, l.db.Rebuild(t.Context(), l.scope))
	after, err := l.db.History(t.Context(), l.scope, root)
	check(t, err)
	if !reflect.DeepEqual(events, after) {
		t.Fatal("changed authoritative history")
	}
	l.call("ops", path, retentionBody(trace, 0), 409)
	l.call("ops", path, retentionBody(l.chainTrace(root, 200), 0), 200)
	l.count("runs WHERE ns=$1 AND snapshot ? 'HistoryRef'", 2)
	l.call("ops", path, retentionBody(l.chainTrace(mid, 200), 2), 200)
	restored := l.chainTrace(root, 200)
	if restored["retentionRevision"] != float64(3) || restored["fingerprint"] == trace["fingerprint"] {
		t.Fatal("stale fingerprint")
	}
	l.call("ops", path, retentionBody(trace, 0), 409)
	if before != l.chainImages() || !reflect.DeepEqual(trace["segments"], restored["segments"]) {
		t.Fatal("round trip changed snapshots")
	}
	l.checkBatch(tail, "first-secret", "two", "three", "four", "five")
}
func TestChainScope(t *testing.T) {
	l := operatorLab(t)
	root, _, tail := l.chainFixture()
	l.finishChain(tail)
	path := "registry/runs/" + tail + "/recovery"
	cmd := retentionBody(l.chainTrace(root, 200), 0)
	l.call("john", path, cmd, 403)
	l.call("ops", path, obj{"action": "trace", "actor": "john"}, 422)
	other := operatorLab(t)
	other.call("ops", path, cmd, 404)
	other.chainTrace(root, 404)
	wrong := l.scope
	wrong.Tenant = "other"
	_, err := l.db.RecoverWorkflow(t.Context(), wrong, store.Credentials{Token: l.sessions["ops"].Token}, root, "scope", store.RecoveryCommand{Action: "trace"})
	if err != store.ErrUnauthenticated {
		t.Fatal(err)
	}
	for _, k := range []any{-1, 4097, nil, "0"} {
		cmd["keep"] = k
		l.call("ops", path, cmd, 422)
	}
	delete(cmd, "keep")
	l.call("ops", path, cmd, 422)
	l.count("runs WHERE ns=$1 AND snapshot ? 'HistoryRef'", 0)
}

// A failed audit INSERT after all snapshot writes and the inbox INSERT
// must roll back both. Reuse the same key concurrently on retry.
func TestChainCommit(t *testing.T) {
	l := operatorLab(t)
	root, _, tail := l.chainFixture()
	l.finishChain(tail)
	ctx := t.Context()
	trace := l.chainTrace(root, 200)
	raw, _ := json.Marshal(retentionBody(trace, 0))
	var cmd store.RecoveryCommand
	check(t, json.Unmarshal(raw, &cmd))
	creds := store.Credentials{Token: l.sessions["ops"].Token}
	key := rand.Text()
	var prior string
	check(t, l.admin.QueryRow(ctx, "SELECT event_id FROM wf.audit WHERE ns=$1 LIMIT 1", l.scope.Namespace).Scan(&prior))
	broken := l.db
	broken.ID = func() string { return prior }
	_, err := broken.RecoverWorkflow(ctx, l.scope, creds, tail, key, cmd)
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.Code != "23505" || pg.TableName != "audit" {
		t.Fatalf("wrong failure %v", err)
	}
	l.count("runs WHERE ns=$1 AND snapshot ? 'HistoryRef'", 0)
	l.count("audit WHERE ns=$1 AND action='compactWorkflow'", 0)
	l.count("inbox WHERE ns=$1 AND disposition->>'action'='compact'", 0)
	type result struct {
		body any
		err  error
	}
	done := make(chan result, 2)
	for range 2 {
		go func() { body, e := l.db.RecoverWorkflow(ctx, l.scope, creds, tail, key, cmd); done <- result{body, e} }()
	}
	for range 2 {
		got := <-done
		check(t, got.err)
		b, e := json.Marshal(got.body)
		check(t, e)
		var receipt obj
		check(t, json.Unmarshal(b, &receipt))
		if receipt["compacted"] != float64(2) || receipt["target"] != trace["fingerprint"] {
			t.Fatal(receipt)
		}
	}
	l.count("inbox WHERE ns=$1 AND disposition->>'action'='compact'", 1)
	l.count("runs WHERE ns=$1 AND snapshot ? 'HistoryRef'", 2)
	l.count("audit WHERE ns=$1 AND action='compactWorkflow'", 1)
	*cmd.Keep = 1
	if _, e := l.db.RecoverWorkflow(ctx, l.scope, creds, tail, key, cmd); e != store.ErrReused {
		t.Fatal(e)
	}
	*cmd.Keep = 0
	l.exec("UPDATE wf.member SET active=false WHERE ns=$1 AND actor='ops'")
	if _, e := l.db.RecoverWorkflow(ctx, l.scope, creds, tail, key, cmd); e != store.ErrUnauthenticated {
		t.Fatal(e)
	}
}

func TestChainEvidence(t *testing.T) {
	for _, mode := range []string{"branch", "missing", "cycle", "seal", "events", "historyRef", "historyAfter", "input", "summary", "unknown", "child", "timer", "lease"} {
		t.Run(mode, func(t *testing.T) {
			l := operatorLab(t)
			root, mid, tail := l.chainFixture()
			l.finishChain(tail)
			path := "registry/runs/" + tail + "/recovery"
			body := retentionBody(l.chainTrace(root, 200), 0)
			badLink := true
			if mode == "historyAfter" || mode == "historyRef" {
				l.call("ops", path, body, 200)
				body = retentionBody(l.chainTrace(tail, 200), 2)
			}
			switch mode {
			case "branch":
				l.exec("INSERT INTO wf.history(tenant,ns,run_id,sequence,id,event_type,actor,payload) SELECT 'acme',$1,child_id,999,$2,'SEGMENT_STARTED','outsider',jsonb_build_object('previous',$3::text) FROM wf.children WHERE ns=$1 LIMIT 1", rand.Text(), root)
			case "missing":
				l.exec("DELETE FROM wf.history WHERE ns=$1 AND run_id=$2 AND sequence=1", mid)
			case "cycle":
				l.exec("UPDATE wf.history SET payload=jsonb_set(payload,'{previous}',to_jsonb($2::text)) WHERE ns=$1 AND run_id=$2 AND sequence=1", mid)
			case "seal":
				l.exec("UPDATE wf.runs SET snapshot=jsonb_set(snapshot,'{Segment,Barrier,Results}','[]') WHERE ns=$1 AND id=$2", mid)
			case "events", "historyAfter":
				l.exec("UPDATE wf.history SET payload='{}' WHERE ns=$1 AND run_id=$2 AND event_type='SEGMENT_CLOSED'", root)
			case "historyRef":
				l.exec("UPDATE wf.runs SET snapshot=jsonb_set(snapshot,'{HistoryRef}','false') WHERE ns=$1 AND id=$2", mid)
			case "input":
				l.exec("UPDATE wf.runs SET input='{}',snapshot=jsonb_set(snapshot,'{Input}','{}') WHERE ns=$1 AND id=$2", tail)
			case "summary":
				l.exec("UPDATE wf.runs SET snapshot=jsonb_set(snapshot,'{Summary}','{}') WHERE ns=$1 AND id=$2", tail)
			case "unknown":
				badLink = false
				l.exec("UPDATE wf.attempts SET disposition='unknown' WHERE ns=$1")
			case "child":
				badLink = false
				l.exec("UPDATE wf.runs SET state='INCIDENT',snapshot=jsonb_set(snapshot,'{Status}',to_jsonb('INCIDENT'::text)) WHERE ns=$1 AND id IN (SELECT child_id FROM wf.children WHERE ns=$1)")
			case "timer":
				badLink = false
				l.exec("UPDATE wf.timers SET cancelled=false,fired_at=NULL WHERE ns=$1 AND run_id=$2 AND cancelled", root)
				l.count("timers WHERE ns=$1 AND NOT cancelled AND fired_at IS NULL", 1)
			case "lease":
				badLink = false
				l.exec("UPDATE wf.attempts SET disposition=NULL WHERE ns=$1")
			}
			before := l.chainImages()
			if badLink {
				if resp := l.chainTrace(tail, 409); resp["code"] != "MISSING_EVIDENCE" {
					t.Fatal(resp)
				}
			} else {
				// Match the changed child counts. The retention guard itself must reject
				// outstanding work even when the fingerprint is current.
				body = retentionBody(l.chainTrace(tail, 200), 0)
			}
			l.call("ops", path, body, 409)
			if before != l.chainImages() {
				t.Fatal("partial retention")
			}
		})
	}
}

func TestChainAutomatic(t *testing.T) {
	l := operatorLab(t)
	l.db.ContinueAfter = 4
	root := l.startBatch("one", "two", "three").ID
	l.batchTick()
	l.applyItem("two", "success")
	l.applyItem("one", "success")
	l.batchTick()
	l.batchTick()
	l.applyItem("three", "success")
	l.batchTick()
	l.batchTick()
	trace := l.chainTrace(root, 200)
	tail := trace["latest"].(string)
	l.checkBatch(tail, "one", "two", "three")
	if len(trace["segments"].([]any)) != 4 {
		t.Fatal(trace)
	}
	path := "registry/runs/" + tail + "/recovery"
	l.call("ops", path, retentionBody(trace, 0), 200)
	l.count("runs WHERE ns=$1 AND snapshot ? 'HistoryRef'", 3)
	l.chainTrace(root, 200)
}

func TestChainActiveReader(t *testing.T) {
	l := operatorLab(t)
	root, _, tail := l.chainFixture()
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	tx, e := l.admin.Begin(ctx)
	check(t, e)
	defer tx.Rollback(t.Context())
	_, e = tx.Exec(ctx, "SELECT id FROM wf.runs WHERE ns=$1 AND id=$2 FOR UPDATE", l.scope.Namespace, tail)
	check(t, e)
	_, e = l.db.RecoverWorkflow(ctx, l.scope, store.Credentials{Token: l.sessions["ops"].Token}, tail, rand.Text(), store.RecoveryCommand{Action: "trace"})
	check(t, e)
	// A second operator who initiated the chain cannot use the read path either.
	check(t, tx.Rollback(ctx))
	l.exec("INSERT INTO wf.member(tenant,ns,actor,issuer,subject,role,unit) VALUES('acme',$1,'kernel','https://test.invalid','kernel','workflow-operator','sales')")
	s, e := l.db.NewSession(t.Context(), l.scope, "https://test.invalid", "kernel", l.now.Add(time.Hour))
	check(t, e)
	l.sessions["kernel"] = s
	l.call("kernel", "registry/runs/"+tail+"/recovery", obj{"action": "trace"}, 403)
	l.finishChain(tail)
	l.call("kernel", "registry/runs/"+tail+"/recovery", retentionBody(l.chainTrace(root, 200), 0), 403)
}

func TestChainRetry(t *testing.T) {
	l := operatorLab(t)
	root := l.startFlow(undoChild, obj{"text": "fixture"}).ID
	failed := l.applyItem("fixture", "failure")
	tail := l.call("ops", "registry/runs/"+root+"/recovery", obj{"action": "retry", "target": failed.Task, "revision": l.segmentStatus(root)["revision"], "reason": "transient_failure", "reference": "OPS-28"}, 200)["next"].(string)
	l.applyItem("fixture", "success")
	trace := l.chainTrace(root, 200)
	if trace["segments"].([]any)[1].(obj)["action"] != "retry" {
		t.Fatal(trace)
	}
	l.call("ops", "registry/runs/"+tail+"/recovery", retentionBody(trace, 0), 200)
	l.count("attempts WHERE ns=$1 AND disposition='failure'", 1)
	l.count("attempts WHERE ns=$1 AND disposition='success'", 1)
	l.chainTrace(root, 200)
}

func TestChainIsolation(t *testing.T) {
	l := operatorLab(t)
	root, _, tail := l.chainFixture()
	l.finishChain(tail)
	path := "registry/runs/" + tail + "/recovery"
	cmd := retentionBody(l.chainTrace(root, 200), 4096)
	cfg := l.db.Pool.Config()
	cfg.ConnConfig.RuntimeParams["default_transaction_isolation"] = "repeatable read"
	pool, e := pgxpool.NewWithConfig(t.Context(), cfg)
	check(t, e)
	defer pool.Close()
	stale := l.db
	stale.Pool = pool
	normal := l.api
	l.api = AccessHandler(stale, l.scope, nil)
	l.call("ops", path, cmd, 403)
	l.api = normal
	receipt := l.call("ops", path, cmd, 200)
	if receipt["compacted"] != float64(0) || receipt["restored"] != float64(0) || receipt["retentionRevision"] != float64(1) {
		t.Fatal(receipt)
	}
	l.call("ops", path, cmd, 409)
	l.count("audit WHERE ns=$1 AND action='compactWorkflow'", 1)
}
