package store

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"example.com/tessora/internal/compiler"
	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/policy"
)

func TestT05T06(t *testing.T) {
	url := os.Getenv("TESSORA_TEST_DATABASE")
	if url == "" {
		t.Skip("requires migrated ephemeral PostgreSQL 16+")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	db := Store{Pool: pool, ID: rand.Text}
	second, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	schedulers := []Store{db, {Pool: second, ID: rand.Text}}
	user := policy.Principal{Tenant: "acme", Namespace: "lab", Actor: "tester"}
	src, err := os.ReadFile("../../examples/fork.yaml")
	if err != nil {
		t.Fatal(err)
	}
	plan, err := compiler.Compile(src)
	if err != nil {
		t.Fatal(err)
	}
	release, err := db.Publish(ctx, user, rand.Text(), src, plan.LockDigest())
	if err != nil {
		t.Fatal(err)
	}
	key := rand.Text()
	input := Object{"text": "hello"}
	run, err := db.Start(ctx, user, key, release.ID, "lab-run-1", input)
	if err != nil {
		t.Fatal(err)
	}
	repeat, err := db.Start(ctx, user, key, release.ID, "lab-run-1", input)
	if err != nil || repeat != run {
		t.Fatal(repeat, err)
	}
	if _, err = db.Start(ctx, user, key, release.ID, "changed", input); !errors.Is(err, ErrReused) {
		t.Fatal(err)
	}
	tasks := map[string]string{}
	err = db.scoped(ctx, user, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, "SELECT pool,id FROM wf.tasks WHERE run_id=$1", run.ID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var pool, id string
			if err := rows.Scan(&pool, &id); err != nil {
				return err
			}
			tasks[pool] = id
		}
		return rows.Err()
	})
	if err != nil || len(tasks) != 2 {
		t.Fatal(tasks, err)
	}
	results := map[string]Object{"echo": {"text": "hello"}, "length": {"length": 5}}
	for _, name := range []string{"echo", "length"} {
		worker := user
		worker.Actor = "worker-" + name
		worker.Pool = name
		var dispatch string
		err = db.scoped(ctx, user, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, "SELECT dispatch_id FROM wf.tasks WHERE id=$1", tasks[name]).Scan(&dispatch)
		})
		if err != nil {
			t.Fatal(err)
		}
		lease, err := db.Claim(ctx, worker, rand.Text(), tasks[name], dispatch)
		if err != nil {
			t.Fatal(err)
		}
		result := Result{Run: run.ID, Task: tasks[name], Dispatch: dispatch, Attempt: lease.Attempt, Epoch: lease.Epoch, Payload: results[name], Status: "success"}
		n := 1
		if name == "length" {
			n = 2
		}
		var wg sync.WaitGroup
		gate := make(chan struct{})
		for i := range n {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-gate
				err := schedulers[i].Apply(ctx, worker, rand.Text(), result)
				if err != nil && !errors.Is(err, ErrStale) {
					t.Error(err)
				}
			}()
		}
		close(gate)
		wg.Wait()
	}
	history, err := db.History(ctx, user, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for i, e := range history {
		counts[e.Type]++
		if e.Sequence != i+1 {
			t.Fatal(e)
		}
	}
	if counts["JOIN_RELEASED"] != 1 || counts["RUN_COMPLETED"] != 1 || counts["TASK_SUCCEEDED"] != 2 {
		t.Fatal(counts)
	}
	err = db.scoped(ctx, user, func(tx pgx.Tx) error {
		var released, successors int
		err := tx.QueryRow(ctx, "SELECT count(*) FILTER (WHERE state='RELEASED'),count(*) FILTER (WHERE node='done') FROM wf.visits WHERE run_id=$1", run.ID).Scan(&released, &successors)
		if released != 1 || successors != 1 {
			t.Errorf("release=%d successors=%d", released, successors)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, foreign := range []policy.Principal{{Tenant: "other", Namespace: "lab", Actor: "tester"}, {Tenant: "acme", Namespace: "other", Actor: "tester"}} {
		if _, err := db.History(ctx, foreign, run.ID); !errors.Is(err, ErrHidden) {
			t.Fatal(err)
		}
		err := db.scoped(ctx, foreign, func(tx pgx.Tx) error {
			tag, err := tx.Exec(ctx, "UPDATE wf.runs SET revision=revision+1 WHERE id=$1", run.ID)
			if tag.RowsAffected() != 0 {
				t.Error("foreign mutation")
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestPauseResumeAndCancel(t *testing.T) {
	url := os.Getenv("TESSORA_TEST_DATABASE")
	if url == "" {
		t.Skip("requires migrated ephemeral PostgreSQL 16+")
	}
	ctx := t.Context()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	db := Store{Pool: pool, ID: rand.Text}
	p := Principal{Tenant: "acme", Namespace: "lab", Actor: "alice"}
	src, err := os.ReadFile("../../examples/fork.yaml")
	if err != nil {
		t.Fatal(err)
	}
	plan, err := compiler.Compile(src)
	if err != nil {
		t.Fatal(err)
	}
	release, err := db.Publish(ctx, p, rand.Text(), src, plan.LockDigest())
	if err != nil {
		t.Fatal(err)
	}
	run, err := db.Start(ctx, p, rand.Text(), release.ID, "actions", Object{"text": "hello"})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ action, want string }{{"pause", "PAUSED"}, {"resume", "RUNNING"}, {"cancel", "CANCELLED"}} {
		if _, err = db.Action(ctx, p, rand.Text(), run.ID, tc.action, "test", run.Revision+1); !errors.Is(err, kernel.ErrConflict) {
			t.Fatal(err)
		}
		run, err = db.Action(ctx, p, rand.Text(), run.ID, tc.action, "test", run.Revision)
		if err != nil || run.Status != tc.want {
			t.Fatal(run, err)
		}
	}
}
