package transport

import (
	"encoding/json"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// A synthetic single-generation history. No change to compiler limits.
// Admin is used only for fixture construction and fault injection.
func (l *lab) seedDense(n int) {
	l.seedPages(1)
	l.exec("UPDATE wf.history SET sequence=$2 WHERE ns=$1 AND run_id='0' AND sequence=2", n)
	l.exec(`INSERT INTO wf.history(tenant,ns,run_id,sequence,id,event_type,actor,payload)
 SELECT 'acme',$1,'0',i,'e-'||i,'STEP_'||i,'kernel',
 CASE WHEN i=23 THEN '{"small":0.025,"large":1e21,"integer":9007199254740991}'::jsonb WHEN i%7=0 THEN 'null'::jsonb ELSE jsonb_build_object('hidden',i,'values',jsonb_build_array(i,true)) END
 FROM generate_series(2,$2::integer-1) i`, n)
	l.exec(`UPDATE wf.runs SET snapshot=jsonb_set(snapshot,'{Events}',(
 SELECT jsonb_agg(jsonb_build_object('sequence',sequence,'id',id,'type',event_type,'data',payload) ORDER BY sequence)
 FROM wf.history WHERE ns=$1 AND run_id='0')) WHERE ns=$1 AND id='0'`)
	_, e := l.admin.Exec(l.t.Context(), "ANALYZE wf.history; ANALYZE wf.runs")
	check(l.t, e)
}

type denseWalk struct {
	l       *lab
	cursor  string
	n, seen int
}

func (w *denseWalk) page(limit int) time.Duration {
	t := w.l.t
	t.Helper()
	req := obj{"action": "events", "limit": limit}
	if w.cursor != "" {
		req["cursor"] = w.cursor
	}
	start := time.Now()
	p := w.l.page("0", req, 200)
	elapsed := time.Since(start)
	list, _ := p["events"].([]any)
	if len(list) != min(limit, w.n-w.seen) {
		t.Fatal("incorrect page length", len(list), w.seen)
	}
	for _, row := range list {
		w.seen++
		ev := row.(obj)
		want := "STEP_" + strconv.Itoa(w.seen)
		if w.seen == 1 {
			want = "RUN_STARTED"
		} else if w.seen == w.n {
			want = "RUN_COMPLETED"
		}
		if len(ev) != 4 || ev["generation"] != float64(0) || ev["run"] != "0" || ev["sequence"] != float64(w.seen) || ev["type"] != want {
			t.Fatal("event order or shape", w.seen)
		}
	}
	if p["more"] != (w.seen < w.n) {
		t.Fatal("incorrect continuation", w.seen)
	}
	w.cursor = p["cursor"].(string)
	raw, _ := json.Marshal(p)
	if strings.Contains(string(raw), "hidden") {
		t.Fatal("payload exposed")
	}
	return elapsed
}

func TestDenseCursor(t *testing.T) {
	l := operatorLab(t)
	w := denseWalk{l: l, n: 600}
	l.seedDense(w.n)
	w.page(7)
	w.page(256)
	// Rewrite a previously consumed prefix, keeping sequence and revision.
	cmd := obj{"action": "events", "cursor": w.cursor, "limit": 1}
	l.exec("UPDATE wf.history SET id='fork' WHERE ns=$1 AND run_id='0' AND sequence=5")
	if l.page("0", cmd, 409)["code"] != "MISSING_EVIDENCE" {
		t.Fatal("failed to detect ledger drift")
	}
	l.exec(`UPDATE wf.runs SET snapshot=jsonb_set(snapshot,'{Events,4,id}','"fork"') WHERE ns=$1 AND id='0'`)
	l.page("0", cmd, 409)
	l.exec("UPDATE wf.history SET id='e-5' WHERE ns=$1 AND run_id='0' AND sequence=5")
	l.exec(`UPDATE wf.runs SET snapshot=jsonb_set(snapshot,'{Events,4,id}','"e-5"') WHERE ns=$1 AND id='0'`)
	w.page(15)
	// An orphan append must not be hidden behind a previously certified page.
	l.exec(`INSERT INTO wf.history(tenant,ns,run_id,sequence,id,event_type,actor,payload)
 VALUES('acme',$1,'0',602,'orphan','BAD','kernel','{}')`)
	l.page("0", cmd, 409)
	l.exec("DELETE FROM wf.history WHERE ns=$1 AND run_id='0' AND sequence=602")
	for w.seen < w.n {
		w.page(43)
	}
	w.page(1)
	other := operatorLab(t)
	other.seedDense(600)
	other.page("0", cmd, 409)
	l.exec("UPDATE wf.auth_session SET revoked_at=now() WHERE ns=$1 AND actor='ops'")
	l.page("0", cmd, 401)
}

func TestDenseScale(t *testing.T) {
	if os.Getenv("TESSORA_DENSE_SCALE") != "1" {
		t.Skip("opt-in dense scale")
	}
	l := operatorLab(t)
	w := denseWalk{l: l, n: 100000}
	start := time.Now()
	l.seedDense(w.n)
	t.Logf("seed %d synthetic events in %s", w.n, time.Since(start))
	start = time.Now()
	check(t, l.db.Rebuild(t.Context(), l.scope))
	t.Logf("scoped rebuild %s", time.Since(start))
	start = time.Now()
	cold := w.page(256)
	t.Logf("cold verification %s", cold)
	var times []time.Duration
	for w.seen < w.n {
		times = append(times, w.page(256))
	}
	w.page(1)
	slices.Sort(times)
	t.Logf("verified %d events in %d pages, elapsed=%s warm p50=%s p99=%s max=%s", w.seen, 1+len(times), time.Since(start), times[len(times)/2], times[99*len(times)/100], times[len(times)-1])
}

// Exercise the administrative path on the isolated database. Roll back
// even if a missing guard unexpectedly allows the statement.
func TestDenseTruncateGuard(t *testing.T) {
	l := operatorLab(t)
	ctx := t.Context()
	tx, e := l.admin.Begin(ctx)
	check(t, e)
	defer tx.Rollback(ctx)
	_, e = tx.Exec(ctx, "TRUNCATE wf.history")
	if e == nil {
		t.Fatal("layout stamps would survive ledger replacement")
	}
	if !strings.Contains(e.Error(), "history replacement forbidden") {
		t.Fatal(e)
	}
}
