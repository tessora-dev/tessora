package transport

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/store"
)

func TestUpgrade041Batch(t *testing.T) {
	l := operatorLab(t)
	src := map040(l.mixedRelease(mixedForward).Digest)
	v1 := l.mixedRelease(src)
	roots := []store.Run{
		l.mixedStart(v1, obj{"items": []any{"secret-1a", "secret-1b", "secret-1c"}}),
		l.mixedStart(v1, obj{"items": []any{"secret-2a", "secret-2b", "secret-2c"}}),
		l.mixedStart(v1, obj{"items": []any{"secret-3a", "secret-3b", "secret-3c"}}),
	}
	v2 := strings.NewReplacer("version: 1.0.0", "version: 1.1.0", "done", "updated", "rows:", "upgraded:").Replace(src)
	target := l.mixedRelease(v2)
	path := "registry/runs/" + roots[0].ID + "/recovery"

	noLeak := func(res obj) {
		t.Helper()
		raw, err := json.Marshal(res)
		check(t, err)
		if strings.Contains(string(raw), "secret-") {
			t.Fatalf("report leaked input: %s", raw)
		}
	}

	planReq := obj{"action": "planUpgrade", "release": target.ID, "reference": "OPS-41"}
	l.call("john", path, planReq, 403)
	planned := l.call("ops", path, planReq, 200)
	noLeak(planned)
	job, ok := planned["job"].(string)
	if !ok || job == "" {
		t.Fatalf("planUpgrade missing job: %v", planned)
	}

	scanReq := obj{"action": "scanUpgrade", "job": job, "limit": 3}
	l.call("john", path, scanReq, 403)
	scanned := l.call("ops", path, scanReq, 200)
	noLeak(scanned)
	if scanned["ready"] != float64(3) {
		t.Fatalf("scanUpgrade ready got %v want 3 (%v)", scanned["ready"], scanned)
	}

	drainReq := obj{"action": "drainUpgrade", "job": job}
	l.call("john", path, drainReq, 403)
	noLeak(l.call("ops", path, drainReq, 200))

	advanceReq := obj{"action": "advanceUpgrade", "job": job, "limit": 1}
	l.call("john", path, advanceReq, 403)
	step := l.call("ops", path, advanceReq, 200)
	noLeak(step)
	if step["moved"] != float64(1) {
		t.Fatalf("first advanceUpgrade moved got %v want 1 (%v)", step["moved"], step)
	}

	pauseReq := obj{"action": "pauseUpgrade", "job": job}
	l.call("john", path, pauseReq, 403)
	noLeak(l.call("ops", path, pauseReq, 200))

	l.call("ops", path, advanceReq, 409)

	resumeReq := obj{"action": "resumeUpgrade", "job": job}
	l.call("john", path, resumeReq, 403)
	noLeak(l.call("ops", path, resumeReq, 200))

	for i := 2; i <= 3; i++ {
		step = l.call("ops", path, advanceReq, 200)
		noLeak(step)
		if step["moved"] != float64(1) {
			t.Fatalf("advanceUpgrade #%d moved got %v want 1 (%v)", i, step["moved"], step)
		}
	}

	statusReq := obj{"action": "upgradeStatus", "job": job, "limit": 3}
	l.call("john", path, statusReq, 403)
	status := l.call("ops", path, statusReq, 200)
	noLeak(status)
	items, ok := status["items"].([]any)
	if !ok || len(items) != 3 {
		t.Fatalf("upgradeStatus items: %v", status)
	}
	wantRuns := map[string]bool{roots[0].ID: true, roots[1].ID: true, roots[2].ID: true}
	seenRuns := map[string]bool{}
	seenSuccessors := map[string]bool{}
	for _, rawItem := range items {
		item, ok := rawItem.(obj)
		if !ok {
			t.Fatalf("unexpected status item: %v", rawItem)
		}
		runID, _ := item["run"].(string)
		successor, _ := item["successor"].(string)
		if !wantRuns[runID] || seenRuns[runID] {
			t.Fatalf("unexpected or duplicate run %q in %v", runID, status)
		}
		if successor == "" || successor == runID || seenSuccessors[successor] {
			t.Fatalf("invalid successor %q for run %q in %v", successor, runID, status)
		}
		if item["result"] != "migrated" {
			t.Fatalf("unexpected result for run %q: %v", runID, item)
		}
		seenRuns[runID] = true
		seenSuccessors[successor] = true
	}

	finishReq := obj{"action": "finishUpgrade", "job": job}
	l.call("john", path, finishReq, 403)
	noLeak(l.call("ops", path, finishReq, 200))

	l.count("history WHERE ns=$1 AND event_type='SEGMENT_CLOSED'", 3)
}

func TestUpgrade041Conflicts(t *testing.T) {
	l := operatorLab(t)
	src := map040(l.mixedRelease(mixedForward).Digest)
	v1 := l.mixedRelease(src)
	root := l.mixedStart(v1, obj{"items": []any{"secret-1", "secret-2", "secret-3"}})
	v2 := strings.NewReplacer(
		"version: 1.0.0", "version: 1.1.0",
		"window: 2", "window: 1",
		"maxItems: 4", "maxItems: 3",
	).Replace(src)
	bad := l.mixedRelease(v2)
	path := "registry/runs/" + root.ID + "/recovery"

	planned := l.call("ops", path, obj{"action": "planUpgrade", "release": bad.ID, "reference": "OPS-41"}, 200)
	job, ok := planned["job"].(string)
	if !ok || job == "" {
		t.Fatalf("planUpgrade missing job: %v", planned)
	}

	l.call("ops", path, obj{"action": "scanUpgrade", "job": job, "limit": 1}, 200)

	status := l.call("ops", path, obj{"action": "upgradeStatus", "job": job, "limit": 1}, 200)
	raw, err := json.Marshal(status)
	check(t, err)
	if strings.Contains(string(raw), "secret-") {
		t.Fatalf("report leaked input: %s", raw)
	}
	items, ok := status["items"].([]any)
	if !ok || len(items) != 1 {
		t.Fatalf("upgradeStatus items: %v", status)
	}
	item, ok := items[0].(obj)
	if !ok {
		t.Fatalf("unexpected status item: %v", items[0])
	}
	if item["result"] != "blocked" {
		t.Fatalf("result got %v want blocked (%v)", item["result"], item)
	}
	rawIssues, ok := item["issues"].([]any)
	if !ok {
		t.Fatalf("missing issues array: %v", item)
	}
	seen := map[string]bool{}
	for _, entry := range rawIssues {
		if s, ok := entry.(string); ok {
			seen[s] = true
		}
	}
	if !seen["input_schema"] || !seen["node:first"] {
		t.Fatalf("issues got %v want input_schema and node:first", rawIssues)
	}

	l.call("ops", path, obj{"action": "drainUpgrade", "job": job}, 409)
	l.call("ops", path, obj{"action": "advanceUpgrade", "job": job, "limit": 1}, 409)
	l.count("history WHERE ns=$1 AND event_type='SEGMENT_CLOSED'", 0)
}

func TestUpgrade041Drain(t *testing.T) {
	l := operatorLab(t)
	src := map040(l.mixedRelease(mixedForward).Digest)
	v1 := l.mixedRelease(src)
	r1 := l.mixedStart(v1, obj{"items": []any{"secret-1a", "secret-1b", "secret-1c"}})
	v2 := strings.NewReplacer("version: 1.0.0", "version: 1.1.0", "done", "updated", "rows:", "upgraded:").Replace(src)
	target := l.mixedRelease(v2)
	path := "registry/runs/" + r1.ID + "/recovery"

	planned := l.call("ops", path, obj{"action": "planUpgrade", "release": target.ID, "reference": "OPS-41"}, 200)
	job, ok := planned["job"].(string)
	if !ok || job == "" {
		t.Fatalf("planUpgrade missing job: %v", planned)
	}

	scanned := l.call("ops", path, obj{"action": "scanUpgrade", "job": job, "limit": 1}, 200)
	if scanned["ready"] != float64(1) {
		t.Fatalf("first scanUpgrade ready got %v want 1 (%v)", scanned["ready"], scanned)
	}

	l.mixedStart(v1, obj{"items": []any{"secret-2a", "secret-2b", "secret-2c"}})

	drained := l.call("ops", path, obj{"action": "drainUpgrade", "job": job}, 200)
	if drained["added"] != float64(1) {
		t.Fatalf("drainUpgrade added got %v want 1 (%v)", drained["added"], drained)
	}

	l.call("ops", path, obj{"action": "scanUpgrade", "job": job, "limit": 2}, 200)

	owner := l.scope
	owner.Actor = "bob"
	startV1 := func() error {
		_, err := l.db.Start(t.Context(), owner, rand.Text(), v1.ID, rand.Text(), obj{"items": []any{"after-drain"}})
		return err
	}
	if err := startV1(); !errors.Is(err, kernel.ErrConflict) {
		t.Fatalf("Start while draining got %v want ErrConflict", err)
	}

	l.call("ops", path, obj{"action": "pauseUpgrade", "job": job}, 200)
	if err := startV1(); !errors.Is(err, kernel.ErrConflict) {
		t.Fatalf("Start while paused got %v want ErrConflict", err)
	}

	l.call("ops", path, obj{"action": "abortUpgrade", "job": job}, 200)
	if err := startV1(); err != nil {
		t.Fatalf("Start after abortUpgrade got %v want nil", err)
	}
}

func TestUpgrade041Pages(t *testing.T) {
	l := operatorLab(t)
	src := map040(l.mixedRelease(mixedForward).Digest)
	v1 := l.mixedRelease(src)
	roots := []store.Run{
		l.mixedStart(v1, obj{"items": []any{"secret-1a", "secret-1b", "secret-1c"}}),
		l.mixedStart(v1, obj{"items": []any{"secret-2a", "secret-2b", "secret-2c"}}),
		l.mixedStart(v1, obj{"items": []any{"secret-3a", "secret-3b", "secret-3c"}}),
	}
	v2 := strings.NewReplacer("version: 1.0.0", "version: 1.1.0", "done", "updated", "rows:", "upgraded:").Replace(src)
	target := l.mixedRelease(v2)
	path := "registry/runs/" + roots[0].ID + "/recovery"

	planned1 := l.call("ops", path, obj{"action": "planUpgrade", "release": target.ID, "reference": "OPS-41"}, 200)
	job1, ok := planned1["job"].(string)
	if !ok || job1 == "" {
		t.Fatalf("planUpgrade #1 missing job: %v", planned1)
	}
	scanned1 := l.call("ops", path, obj{"action": "scanUpgrade", "job": job1, "limit": 3}, 200)
	if scanned1["ready"] != float64(3) {
		t.Fatalf("scanUpgrade #1 ready got %v want 3 (%v)", scanned1["ready"], scanned1)
	}
	l.call("ops", path, obj{"action": "drainUpgrade", "job": job1}, 200)

	planned2 := l.call("ops", path, obj{"action": "planUpgrade", "release": target.ID, "reference": "OPS-42"}, 200)
	job2, ok := planned2["job"].(string)
	if !ok || job2 == "" || job2 == job1 {
		t.Fatalf("planUpgrade #2 invalid job: %v", planned2)
	}
	scanned2 := l.call("ops", path, obj{"action": "scanUpgrade", "job": job2, "limit": 3}, 200)
	if scanned2["ready"] != float64(3) {
		t.Fatalf("scanUpgrade #2 ready got %v want 3 (%v)", scanned2["ready"], scanned2)
	}
	l.call("ops", path, obj{"action": "drainUpgrade", "job": job2}, 409)

	advanced := l.call("ops", path, obj{"action": "advanceUpgrade", "job": job1, "limit": 3}, 200)
	if advanced["moved"] != float64(3) {
		t.Fatalf("advanceUpgrade moved got %v want 3 (%v)", advanced["moved"], advanced)
	}

	wantRuns := map[string]bool{roots[0].ID: true, roots[1].ID: true, roots[2].ID: true}
	seenRuns := map[string]bool{}
	seenSuccessors := map[string]bool{}
	after := ""
	for pageNo := 1; pageNo <= 3; pageNo++ {
		req := obj{"action": "upgradeStatus", "job": job1, "limit": 1}
		if after != "" {
			req["after"] = after
		}
		page := l.call("ops", path, req, 200)
		raw, err := json.Marshal(page)
		check(t, err)
		if strings.Contains(string(raw), "secret-") {
			t.Fatalf("page %d leaked input: %s", pageNo, raw)
		}
		items, ok := page["items"].([]any)
		if !ok || len(items) != 1 {
			t.Fatalf("page %d items: %v", pageNo, page)
		}
		item, ok := items[0].(obj)
		if !ok {
			t.Fatalf("page %d item: %v", pageNo, items[0])
		}
		runID, _ := item["run"].(string)
		successor, _ := item["successor"].(string)
		if !wantRuns[runID] || seenRuns[runID] {
			t.Fatalf("page %d unexpected or duplicate run %q in %v", pageNo, runID, page)
		}
		if successor == "" || successor == runID || seenSuccessors[successor] {
			t.Fatalf("page %d invalid successor %q for run %q in %v", pageNo, successor, runID, page)
		}
		if item["result"] != "migrated" {
			t.Fatalf("page %d result: %v", pageNo, item)
		}
		seenRuns[runID] = true
		seenSuccessors[successor] = true
		nextAfter, hasAfter := page["after"]
		if pageNo < 3 {
			cursor, ok := nextAfter.(string)
			if !hasAfter || !ok || cursor == "" {
				t.Fatalf("page %d missing after cursor: %v", pageNo, page)
			}
			after = cursor
		} else if hasAfter && nextAfter != nil {
			t.Fatalf("last page unexpected after cursor: %v", page)
		}
	}

	l.call("ops", path, obj{"action": "finishUpgrade", "job": job1}, 200)

	owner := l.scope
	owner.Actor = "bob"
	if _, err := l.db.Start(t.Context(), owner, rand.Text(), v1.ID, rand.Text(), obj{"items": []any{"after-finish"}}); !errors.Is(err, kernel.ErrConflict) {
		t.Fatalf("Start after finishUpgrade got %v want ErrConflict", err)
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
