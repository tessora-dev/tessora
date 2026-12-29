package transport

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"testing"

	"example.com/tessora/internal/store"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Both reads and writes must compare complete JSONB objects. Counting rows
// or accepting a matching projection of the snapshot would miss corruption.
func TestInlineLedgerEquality(t *testing.T) {
	for _, tc := range []struct{ name, damage string }{
		{"equal", ""},
		{"missingNull", "UPDATE wf.runs SET snapshot=snapshot #- '{Events,254,data}' WHERE ns=$1"},
		{"extraKey", "UPDATE wf.runs SET snapshot=jsonb_set(snapshot,'{Events,255,extra}','null') WHERE ns=$1"},
		{"wrongType", "UPDATE wf.runs SET snapshot=jsonb_set(snapshot,'{Events,255,data,i}','\"256\"') WHERE ns=$1"},
		{"reordered", "UPDATE wf.runs SET snapshot=jsonb_set(jsonb_set(snapshot,'{Events,255}',snapshot#>'{Events,254}'),'{Events,254}',snapshot#>'{Events,255}') WHERE ns=$1"},
		{"tail", "UPDATE wf.history SET payload='{}' WHERE ns=$1 AND sequence=256"},
		{"sameGap", "WITH removed AS (DELETE FROM wf.history WHERE ns=$1 AND sequence=255) UPDATE wf.runs SET snapshot=snapshot #- '{Events,254}' WHERE ns=$1"},
		{"longLedger", "UPDATE wf.runs SET snapshot=snapshot #- '{Events,256}' WHERE ns=$1"},
		{"gap", "DELETE FROM wf.history WHERE ns=$1 AND sequence=255"},
		{"maxBigint", "UPDATE wf.history SET sequence=9223372036854775807 WHERE ns=$1 AND sequence=256"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Keep the damaged image at the conversion threshold even
			// when the mutation removes one array element.
			n := 256
			if tc.name == "sameGap" || tc.name == "longLedger" {
				n++
			}
			l, r := liveFixture(t, n)
			l.exec("UPDATE wf.history SET payload='null'::jsonb WHERE ns=$1 AND sequence=255")
			l.seedInline(r, n)
			// Equal numeric values need not have the same textual scale.
			l.exec("UPDATE wf.runs SET snapshot=jsonb_set(snapshot,'{Events,255,data,i}','256.0'::jsonb) WHERE ns=$1")
			page := obj{"action": "events", "limit": 1}
			if tc.damage == "" {
				l.page(r.ID, page, 200)
				_, err := l.flip(r, rand.Text())
				check(t, err)
				l.count("runs WHERE ns=$1 AND snapshot ? 'Live'", 1)
				return
			}
			l.exec(tc.damage)
			ledger := func() string {
				var image string
				check(t, l.admin.QueryRow(t.Context(), "SELECT jsonb_agg(to_jsonb(h) ORDER BY sequence)::text FROM wf.history h WHERE ns=$1 AND run_id=$2", l.scope.Namespace, r.ID).Scan(&image))
				return image
			}
			before := ledger()
			denial := l.page(r.ID, page, 409)
			if denial["events"] != nil || denial["cursor"] != nil {
				t.Fatal("partial delivery")
			}
			_, err := l.flip(r, rand.Text())
			if !errors.Is(err, store.ErrEvidence) {
				t.Fatalf("conversion error %v", err)
			}
			l.count("runs WHERE ns=$1 AND state='RUNNING' AND revision=1 AND live_epoch IS NULL", 1)
			if ledger() != before {
				t.Fatal("rejection changed history")
			}
		})
	}
}

func TestInlineEmpty(t *testing.T) {
	for _, image := range []string{"[]", "null", "{}"} {
		t.Run(image, func(t *testing.T) {
			l, r := liveFixture(t, 256)
			l.exec("UPDATE wf.runs SET snapshot=jsonb_set(snapshot,'{Events}',$2::jsonb) WHERE ns=$1", image)
			l.page(r.ID, obj{"action": "events", "limit": 1}, 409)
		})
	}
}

func TestInlineCheckpointEvidence(t *testing.T) {
	l := cutLab(t)
	r := l.startFlow(signalCut, l.caseInput())
	view := l.segmentStatus(r.ID)
	l.seedInline(r, 32)
	l.exec("UPDATE wf.runs SET snapshot=jsonb_set(snapshot,'{Events,31,extra}','null') WHERE ns=$1")
	cmd := obj{"action": "continue", "reason": "history_limit", "target": view["pendingVisit"], "revision": view["revision"], "reference": "OPS-35"}
	l.page(r.ID, cmd, 409)
	l.count("runs WHERE ns=$1", 1)
	l.count("timers WHERE ns=$1 AND NOT cancelled", 1)
	l.exec("UPDATE wf.runs SET snapshot=snapshot #- '{Events,31,extra}' WHERE ns=$1")
	l.page(r.ID, cmd, 200)
}

func TestChainBatchRestoreRetry(t *testing.T) {
	l := operatorLab(t)
	root, mid, tail := l.chainFixture()
	l.finishChain(tail)
	before := l.chainImages()
	view := obj{"action": "segments", "limit": 1}
	p := l.page(root, view, 200)
	for range 2 {
		p = l.page(tail, batchCmd(p, 0, 3), 200)
	}
	l.count("runs WHERE ns=$1 AND snapshot ? 'HistoryRef'", 2)
	p = l.page(tail, batchCmd(p, 10000, 3), 200)
	p = l.page(tail, batchCmd(p, 10000, 1), 200)
	l.count("runs WHERE ns=$1 AND snapshot ? 'HistoryRef'", 1)
	halfway := l.chainImages()
	raw, err := json.Marshal(batchCmd(p, 10000, 2))
	check(t, err)
	var cmd store.RecoveryCommand
	check(t, json.Unmarshal(raw, &cmd))
	ctx := t.Context()
	creds := store.Credentials{Token: l.sessions["ops"].Token}
	key := rand.Text()
	broken := l.db
	var prior string
	check(t, l.admin.QueryRow(ctx, "SELECT event_id FROM wf.audit WHERE ns=$1 LIMIT 1", l.scope.Namespace).Scan(&prior))
	broken.ID = func() string { return prior }
	_, err = broken.RecoverWorkflow(ctx, l.scope, creds, tail, key, cmd)
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.Code != "23505" || pg.TableName != "audit" || l.chainImages() != halfway {
		t.Fatalf("second restore did not roll back at audit insertion: %v", err)
	}
	pool, err := pgxpool.NewWithConfig(ctx, l.db.Pool.Config())
	check(t, err)
	defer pool.Close()
	l.db.Pool = pool
	l.api = AccessHandler(l.db, l.scope, nil)
	if l.page(mid, view, 200)["batch"].(obj)["nextGeneration"] != float64(1) {
		t.Fatal("lost first batch")
	}
	for range 2 {
		_, err = l.db.RecoverWorkflow(ctx, l.scope, creds, tail, key, cmd)
		check(t, err)
	}
	batch := l.page(root, view, 200)["batch"].(obj)
	if batch["phase"] != "done" || batch["changed"] != float64(2) || l.chainImages() != before {
		t.Fatal("restore replay changed the result", batch)
	}
}

// Simulate loss of the authoritative rows after a successful preflight.
// Neither restore path can manufacture Events from an empty set.
func TestChainEmptySourceRestore(t *testing.T) {
	for _, mode := range []string{"legacy", "batch"} {
		t.Run(mode, func(t *testing.T) {
			l := operatorLab(t)
			root, mid, tail := l.chainFixture()
			l.finishChain(tail)
			l.page(tail, retentionBody(l.chainTrace(root, 200), 0), 200)
			cmd := retentionBody(l.chainTrace(root, 200), 2)
			if mode == "batch" {
				page := l.page(root, obj{"action": "segments", "limit": 1}, 200)
				preflight := l.page(tail, batchCmd(page, 2, 3), 200)
				if preflight["batch"].(obj)["phase"] != "apply" {
					t.Fatal("preflight incomplete")
				}
				cmd = batchCmd(preflight, 2, 3)
			}
			packed := l.chainImages()
			l.exec("DELETE FROM wf.history WHERE ns=$1 AND run_id=$2", mid)
			l.page(tail, cmd, 409)
			if l.chainImages() != packed {
				t.Fatal("rewrote incomplete evidence")
			}
		})
	}
}
