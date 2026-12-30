package transport

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/store"
)

func upgrade042NoLeak(t *testing.T, res obj) {
	t.Helper()
	raw, err := json.Marshal(res)
	check(t, err)
	if strings.Contains(string(raw), "secret-") {
		t.Fatalf("report leaked input: %s", raw)
	}
}

func upgrade042CallKey(t *testing.T, l *lab, user, path, key string, body obj, status int) obj {
	t.Helper()
	b, err := json.Marshal(body)
	check(t, err)
	r := httptest.NewRequest("POST", "/v1/namespaces/"+l.scope.Namespace+"/"+path, bytes.NewReader(b))
	r.Header.Set("Authorization", "Bearer "+l.sessions[user].Token)
	r.Header.Set("Idempotency-Key", key)
	w := httptest.NewRecorder()
	l.api.ServeHTTP(w, r)
	if w.Code != status {
		t.Fatalf("%s %s got %d want %d %s", user, path, w.Code, status, w.Body)
	}
	if strings.Contains(w.Body.String(), "secret-") {
		t.Fatalf("%s %s leaked input: %s", user, path, w.Body)
	}
	var out obj
	check(t, json.Unmarshal(w.Body.Bytes(), &out))
	return out
}

func upgrade042Setup(t *testing.T, n int) (*lab, store.Release, store.Release, []store.Run, string) {
	t.Helper()
	l := operatorLab(t)
	v1, v2 := l.upgradePair(map040(l.mixedRelease(mixedForward).Digest))
	roots := make([]store.Run, 0, n)
	for i := range n {
		roots = append(roots, l.mixedStart(v1, obj{"items": []any{
			fmt.Sprintf("secret-%da", i+1),
			fmt.Sprintf("secret-%db", i+1),
			fmt.Sprintf("secret-%dc", i+1),
		}}))
	}
	return l, v1, v2, roots, "registry/runs/" + roots[0].ID + "/recovery"
}

func upgrade042Status(t *testing.T, l *lab, path, job string, limit int) obj {
	t.Helper()
	st := l.call("ops", path, obj{"action": "upgradeStatus", "job": job, "limit": limit}, 200)
	upgrade042NoLeak(t, st)
	return st
}

func upgrade042ClosedCount(t *testing.T, l *lab) int {
	t.Helper()
	var n int
	check(t, l.admin.QueryRow(t.Context(), "SELECT count(*) FROM wf.history WHERE ns=$1 AND event_type='SEGMENT_CLOSED'", l.scope.Namespace).Scan(&n))
	return n
}

func upgrade042RunUntilFinished(t *testing.T, l *lab, path, job string, limit, maxSteps int) obj {
	t.Helper()
	for step := range maxSteps {
		more, err := l.db.StepUpgrade(t.Context(), l.scope, 1)
		check(t, err)
		st := upgrade042Status(t, l, path, job, limit)
		if st["phase"] == "finished" {
			return st
		}
		if !more {
			t.Fatalf("StepUpgrade returned false at step %d before finished: %v", step+1, st)
		}
	}
	t.Fatalf("upgrade job %s did not reach finished within %d steps", job, maxSteps)
	return nil
}

func upgrade042StepUntilClosed(t *testing.T, l *lab, want, maxSteps int) {
	t.Helper()
	for step := range maxSteps {
		more, err := l.db.StepUpgrade(t.Context(), l.scope, 1)
		check(t, err)
		if upgrade042ClosedCount(t, l) >= want {
			return
		}
		if !more {
			t.Fatalf("StepUpgrade returned false at step %d with closed=%d want %d", step+1, upgrade042ClosedCount(t, l), want)
		}
	}
	t.Fatalf("closed count=%d did not reach %d within %d steps", upgrade042ClosedCount(t, l), want, maxSteps)
}

func upgrade042CheckMigrated(t *testing.T, status obj, roots []store.Run) {
	t.Helper()
	if status["phase"] != "finished" {
		t.Fatalf("phase got %v want finished (%v)", status["phase"], status)
	}
	items, ok := status["items"].([]any)
	if !ok || len(items) != len(roots) {
		t.Fatalf("upgradeStatus items got %d want %d (%v)", len(items), len(roots), status)
	}
	wantRuns := make(map[string]bool, len(roots))
	for _, r := range roots {
		wantRuns[r.ID] = true
	}
	seenRuns := make(map[string]bool, len(roots))
	seenSuccessors := make(map[string]bool, len(roots))
	for _, raw := range items {
		item, ok := raw.(obj)
		if !ok {
			t.Fatalf("unexpected status item: %v", raw)
		}
		runID, _ := item["run"].(string)
		successor, _ := item["successor"].(string)
		if !wantRuns[runID] || seenRuns[runID] {
			t.Fatalf("unexpected or duplicate run %q in %v", runID, status)
		}
		if successor == "" || successor == runID || seenSuccessors[successor] {
			t.Fatalf("invalid or duplicate successor %q for run %q in %v", successor, runID, status)
		}
		if item["result"] != "migrated" {
			t.Fatalf("run %q result got %v want migrated (%v)", runID, item["result"], item)
		}
		seenRuns[runID] = true
		seenSuccessors[successor] = true
	}
}

func TestUpgrade042Auto(t *testing.T) {
	l, v1, v2, roots, path := upgrade042Setup(t, 3)

	planReq := obj{"action": "planUpgrade", "release": v2.ID, "reference": "OPS-42"}
	l.call("john", path, planReq, 403)
	planned := l.call("ops", path, planReq, 200)
	upgrade042NoLeak(t, planned)
	job, ok := planned["job"].(string)
	if !ok || job == "" {
		t.Fatalf("planUpgrade missing job: %v", planned)
	}

	autoReq := obj{"action": "autoUpgrade", "job": job}
	l.call("john", path, autoReq, 403)
	if st := upgrade042Status(t, l, path, job, 3); st["phase"] != "planned" {
		t.Fatalf("phase after non-operator denial got %v want planned", st["phase"])
	}

	// Approve directly after planUpgrade (no prior scanUpgrade or drainUpgrade)
	// and verify idempotent replay with the same key.
	key := rand.Text()
	first := upgrade042CallKey(t, l, "ops", path, key, autoReq, 200)
	if first["job"] != job || first["phase"] != "draining" {
		t.Fatalf("autoUpgrade receipt got %v want job=%s phase=draining", first, job)
	}
	replay := upgrade042CallKey(t, l, "ops", path, key, autoReq, 200)
	if replay["job"] != job || replay["phase"] != "draining" {
		t.Fatalf("autoUpgrade replay got %v want job=%s phase=draining", replay, job)
	}
	l.count("upgrade_log WHERE ns=$1 AND action='autoUpgrade'", 1)
	upgrade042CallKey(t, l, "ops", path, key, obj{"action": "pauseUpgrade", "job": job}, 409)
	l.call("ops", path, autoReq, 409)

	// autoUpgrade atomically drains into draining and fences old admission.
	if st := upgrade042Status(t, l, path, job, 3); st["phase"] != "draining" {
		t.Fatalf("phase after autoUpgrade got %v want draining", st["phase"])
	}
	owner := l.scope
	owner.Actor = "bob"
	if _, err := l.db.Start(t.Context(), owner, rand.Text(), v1.ID, rand.Text(), obj{"items": []any{"after-auto"}}); !errors.Is(err, kernel.ErrConflict) {
		t.Fatalf("Start after autoUpgrade got %v want ErrConflict", err)
	}

	status := upgrade042RunUntilFinished(t, l, path, job, 3, 64)
	upgrade042CheckMigrated(t, status, roots)

	more, err := l.db.StepUpgrade(t.Context(), l.scope, 1)
	check(t, err)
	if more {
		t.Fatal("StepUpgrade returned true after finished")
	}

	if _, err := l.db.Start(t.Context(), owner, rand.Text(), v1.ID, rand.Text(), obj{"items": []any{"after-finished"}}); !errors.Is(err, kernel.ErrConflict) {
		t.Fatalf("Start after auto finish got %v want ErrConflict", err)
	}

	for range 6 {
		l.batchTick()
	}
	l.count("history WHERE ns=$1 AND event_type='SEGMENT_CLOSED'", 3)
	l.count("children WHERE ns=$1", 9)
	l.count("runs WHERE ns=$1 AND state='CONTINUED'", 3)
	l.count("runs WHERE ns=$1 AND snapshot->'Summary'->'rows' IS NOT NULL", 0)
	for _, want := range []string{
		`[{"text":"secret-1a"},{"text":"secret-1b"},{"text":"secret-1c"}]`,
		`[{"text":"secret-2a"},{"text":"secret-2b"},{"text":"secret-2c"}]`,
		`[{"text":"secret-3a"},{"text":"secret-3b"},{"text":"secret-3c"}]`,
	} {
		l.count(`runs WHERE ns=$1 AND snapshot->'Summary'->'upgraded'='`+want+`'::jsonb`, 1)
	}
}

func TestUpgrade042ConcurrentReplicas(t *testing.T) {
	const rootCount = 6
	l, _, v2, roots, path := upgrade042Setup(t, rootCount)

	planned := l.call("ops", path, obj{"action": "planUpgrade", "release": v2.ID, "reference": "OPS-42"}, 200)
	job, ok := planned["job"].(string)
	if !ok || job == "" {
		t.Fatalf("planUpgrade missing job: %v", planned)
	}
	approved := l.call("ops", path, obj{"action": "autoUpgrade", "job": job}, 200)
	if approved["phase"] != "draining" {
		t.Fatalf("autoUpgrade phase got %v want draining", approved["phase"])
	}

	pool2, err := pgxpool.New(t.Context(), os.Getenv("TESSORA_TEST_DATABASE"))
	check(t, err)
	t.Cleanup(pool2.Close)
	fixedNow := l.now
	replicas := []store.Store{
		{Pack: l.db.Pack, Pool: l.db.Pool, ID: rand.Text, Now: func() time.Time { return fixedNow }, WorkflowRecovery: true},
		{Pack: l.db.Pack, Pool: pool2, ID: rand.Text, Now: func() time.Time { return fixedNow }, WorkflowRecovery: true},
	}

	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	ready := make(chan struct{})
	errs := make(chan error, len(replicas))
	var done atomic.Bool
	for idx, rep := range replicas {
		go func(id int, db store.Store) {
			<-ready
			for step := range 200 {
				if done.Load() {
					errs <- nil
					return
				}
				more, err := db.StepUpgrade(ctx, l.scope, 1)
				if err != nil {
					errs <- fmt.Errorf("replica %d step %d: %w", id, step+1, err)
					return
				}
				if !more {
					var phase string
					if err := l.admin.QueryRow(ctx, "SELECT phase FROM wf.upgrade_job WHERE ns=$1 AND id=$2", l.scope.Namespace, job).Scan(&phase); err != nil {
						errs <- fmt.Errorf("replica %d phase check: %w", id, err)
						return
					}
					if phase == "finished" {
						done.Store(true)
						errs <- nil
						return
					}
					time.Sleep(5 * time.Millisecond)
				}
			}
			errs <- fmt.Errorf("replica %d exceeded step budget before finished", id)
		}(idx+1, rep)
	}
	close(ready)
	for range replicas {
		check(t, <-errs)
	}

	status := upgrade042Status(t, l, path, job, rootCount)
	upgrade042CheckMigrated(t, status, roots)
	l.count("history WHERE ns=$1 AND event_type='SEGMENT_CLOSED'", rootCount)
	l.count("runs WHERE ns=$1 AND state='CONTINUED'", rootCount)
	l.count("upgrade_item WHERE ns=$1 AND result='migrated' AND successor IS NOT NULL", rootCount)
	l.count("upgrade_log WHERE ns=$1 AND result='migrated'", rootCount)

	var distinctSuccessors, targetRuns int
	check(t, l.admin.QueryRow(t.Context(), "SELECT count(DISTINCT successor) FROM wf.upgrade_item WHERE ns=$1 AND job=$2", l.scope.Namespace, job).Scan(&distinctSuccessors))
	check(t, l.admin.QueryRow(t.Context(), "SELECT count(*) FROM wf.runs WHERE ns=$1 AND release_id=$2", l.scope.Namespace, v2.ID).Scan(&targetRuns))
	if distinctSuccessors != rootCount || targetRuns != rootCount {
		t.Fatalf("successors mismatch: distinct=%d targetRuns=%d want %d", distinctSuccessors, targetRuns, rootCount)
	}
}

func TestUpgrade042PauseResume(t *testing.T) {
	l, v1, v2, roots, path := upgrade042Setup(t, 3)

	planned := l.call("ops", path, obj{"action": "planUpgrade", "release": v2.ID, "reference": "OPS-42"}, 200)
	job, ok := planned["job"].(string)
	if !ok || job == "" {
		t.Fatalf("planUpgrade missing job: %v", planned)
	}
	if got := l.call("ops", path, obj{"action": "autoUpgrade", "job": job}, 200); got["phase"] != "draining" {
		t.Fatalf("autoUpgrade phase got %v want draining", got["phase"])
	}

	upgrade042StepUntilClosed(t, l, 1, 16)
	closedBeforePause := upgrade042ClosedCount(t, l)
	if closedBeforePause >= len(roots) {
		t.Fatalf("expected remaining roots before pause, closed=%d total=%d", closedBeforePause, len(roots))
	}

	l.call("john", path, obj{"action": "pauseUpgrade", "job": job}, 403)
	if got := l.call("ops", path, obj{"action": "pauseUpgrade", "job": job}, 200); got["phase"] != "paused" {
		t.Fatalf("pauseUpgrade phase got %v want paused", got["phase"])
	}

	owner := l.scope
	owner.Actor = "bob"
	if _, err := l.db.Start(t.Context(), owner, rand.Text(), v1.ID, rand.Text(), obj{"items": []any{"while-paused"}}); !errors.Is(err, kernel.ErrConflict) {
		t.Fatalf("Start while paused got %v want ErrConflict", err)
	}

	for range 2 {
		more, err := l.db.StepUpgrade(t.Context(), l.scope, 1)
		check(t, err)
		if more {
			t.Fatal("StepUpgrade advanced while paused")
		}
	}
	if got := upgrade042ClosedCount(t, l); got != closedBeforePause {
		t.Fatalf("closed count changed while paused: got %d want %d", got, closedBeforePause)
	}
	if st := upgrade042Status(t, l, path, job, 3); st["phase"] != "paused" {
		t.Fatalf("phase while paused got %v want paused", st["phase"])
	}

	l.call("john", path, obj{"action": "resumeUpgrade", "job": job}, 403)
	if got := l.call("ops", path, obj{"action": "resumeUpgrade", "job": job}, 200); got["phase"] != "draining" {
		t.Fatalf("resumeUpgrade phase got %v want draining", got["phase"])
	}

	status := upgrade042RunUntilFinished(t, l, path, job, 3, 64)
	upgrade042CheckMigrated(t, status, roots)
	l.count("history WHERE ns=$1 AND event_type='SEGMENT_CLOSED'", len(roots))
}

func TestUpgrade042Abort(t *testing.T) {
	l, v1, v2, roots, path := upgrade042Setup(t, 3)

	planned := l.call("ops", path, obj{"action": "planUpgrade", "release": v2.ID, "reference": "OPS-42"}, 200)
	job, ok := planned["job"].(string)
	if !ok || job == "" {
		t.Fatalf("planUpgrade missing job: %v", planned)
	}
	if got := l.call("ops", path, obj{"action": "autoUpgrade", "job": job}, 200); got["phase"] != "draining" {
		t.Fatalf("autoUpgrade phase got %v want draining", got["phase"])
	}

	upgrade042StepUntilClosed(t, l, 1, 16)
	closedBeforeAbort := upgrade042ClosedCount(t, l)
	if closedBeforeAbort >= len(roots) {
		t.Fatalf("expected remaining roots before abort, closed=%d total=%d", closedBeforeAbort, len(roots))
	}

	l.call("john", path, obj{"action": "abortUpgrade", "job": job}, 403)
	if got := l.call("ops", path, obj{"action": "abortUpgrade", "job": job}, 200); got["phase"] != "aborted" {
		t.Fatalf("abortUpgrade phase got %v want aborted", got["phase"])
	}

	for range 3 {
		more, err := l.db.StepUpgrade(t.Context(), l.scope, 1)
		check(t, err)
		if more {
			t.Fatal("StepUpgrade advanced after abortUpgrade")
		}
	}
	if got := upgrade042ClosedCount(t, l); got != closedBeforeAbort {
		t.Fatalf("closed count changed after abort: got %d want %d", got, closedBeforeAbort)
	}
	if st := upgrade042Status(t, l, path, job, 3); st["phase"] != "aborted" {
		t.Fatalf("phase after abort got %v want aborted", st["phase"])
	}

	owner := l.scope
	owner.Actor = "bob"
	if _, err := l.db.Start(t.Context(), owner, rand.Text(), v1.ID, rand.Text(), obj{"items": []any{"after-abort"}}); err != nil {
		t.Fatalf("Start after abortUpgrade got %v want nil", err)
	}
	l.call("ops", path, obj{"action": "autoUpgrade", "job": job}, 409)
	l.call("ops", path, obj{"action": "resumeUpgrade", "job": job}, 409)
}
