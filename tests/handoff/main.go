// Test-only Store driver. Each phase starts in a new process on one of two hosts.
package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"time"

	"example.com/tessora/examples/packs"
	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/store"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const graph = `apiVersion: wf/v1
kind: Workflow
namespace: lab
name: handoff
version: 1.0.0
start: first
nodes:
- {id: first, kind: call, uses: lab.echo@1.0.0, deadline: P46D, bind: {text: abc}, edges: {ok: inspect}}
- {id: inspect, kind: decision, uses: maintenance.inspection@1.0.0, bind: {defect: $input.defect}, edges: {pass: done, hold: repair}}
- {id: done, kind: end, outcome: COMPLETED, edges: {}}
- {id: repair, kind: end, outcome: REJECTED, edges: {}}
`

const old = "maintenance@1.0.0"
const next = "maintenance@1.1.0"

func require(ok bool, step string) {
	if !ok {
		log.Fatal(step)
	}
}
func check(err error) {
	if err != nil {
		log.Output(2, err.Error())
		os.Exit(1)
	}
}

func main() {
	log.SetFlags(log.Lshortfile)
	if len(os.Args) == 2 && os.Args[1] == "work" && os.Getenv("TESSORA_HANDOFF") == "ephemeral" {
		runWorker()
		return
	}
	var cfg config
	require(os.Getenv("TESSORA_HANDOFF") == "ephemeral" && json.NewDecoder(os.Stdin).Decode(&cfg) == nil, "use tests/handoff/run.py")
	limit := 25 * time.Second
	if cfg.Phase == "hosts" {
		limit = 180 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	pool, err := pgxpool.New(ctx, cfg.DSN)
	require(err == nil && pool.Ping(ctx) == nil, "fixture connection failed")
	defer pool.Close()
	var safe bool
	check(pool.QueryRow(ctx, `SELECT current_user='runner' AND current_database()='handoff' AND NOT rolsuper AND NOT rolbypassrls
 AND current_setting('server_version_num')::int/10000=16 AND (SELECT ssl FROM pg_stat_ssl WHERE pid=pg_backend_pid())
 FROM pg_roles WHERE rolname=current_user`).Scan(&safe))
	require(safe, "unexpected fixture identity")
	selector, host := old, "A"
	switch cfg.Phase {
	case "hosts", "ha-readonly", "ha-standby", "ha-start", "publisher-exit", "first-worker", "blocked-pull", "claim-race", "back", "begin", "stale", "ready-stale", "return":
	case "replay", "ha-a":
		selector = next
	case "ha-activate", "ha-promoted", "ha-b", "ha-finish", "activate", "redrive", "replacement", "late-result", "commit-exit", "resume", "adopt", "result", "settle", "restart", "retired":
		selector, host = next, "B"
	default:
		log.Fatal("unknown phase")
	}
	catalog, err := packs.Catalog()
	check(err)
	pack, err := catalog.Load(selector)
	check(err)
	db := store.Store{Pool: pool, ID: rand.Text, Pack: pack, PackCatalog: catalog}
	p := store.Principal{Tenant: "acme", Namespace: "lab", Actor: "host-" + host}
	worker := p
	worker.Actor = "echo-fixture"
	stage := func(target string, revision int64) {
		dst, err := catalog.Load(target)
		check(err)
		m := dst.Manifest()
		s, err := db.NewSession(ctx, p, "https://fixture.invalid", "pilot", time.Now().Add(time.Hour))
		check(err)
		_, err = db.ManagePacks(ctx, p, store.Credentials{Token: s.Token, CSRF: s.CSRF, CookieWrite: true}, rand.Text(), store.PackCommand{Action: "stage", Revision: revision, Target: m.Selector, Pin: m.Digest})
		check(err)
	}
	if cfg.Bus != "" {
		brokerPhase(ctx, cfg, db, p, stage)
		return
	}
	plan, err := pack.Compile([]byte(graph))
	check(err)
	if cfg.Phase == "begin" {
		check(db.AdoptPack(ctx, p))
		rel, err := db.Publish(ctx, p, rand.Text(), []byte(graph), plan.LockDigest())
		check(err)
		r, err := db.Start(ctx, p, rand.Text(), rel.ID, "handoff", store.Object{"defect": false})
		check(err)
		require(r.Status == "WAITING", "parent did not wait")
	}
	// Read only the isolated fixture's dispatch. No worker receives database credentials.
	f := store.Result{Status: "success", Payload: store.Object{"text": "abc"}}
	var release string
	check(pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT set_config('wf.tenant',$1,true),set_config('wf.ns',$2,true)", p.Tenant, p.Namespace); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `SELECT r.release_id,t.run_id,t.id,t.dispatch_id,t.pool,t.epoch,coalesce(a.id,'')
 FROM wf.runs r JOIN wf.children c ON c.tenant=r.tenant AND c.ns=r.ns AND c.run_id=r.id
 JOIN wf.tasks t ON t.tenant=r.tenant AND t.ns=r.ns AND t.run_id=c.child_id
 LEFT JOIN wf.attempts a ON a.tenant=t.tenant AND a.ns=t.ns AND a.task_id=t.id AND a.epoch=t.epoch
 WHERE r.tenant=$1 AND r.ns=$2 AND r.business_key='handoff'`, p.Tenant, p.Namespace).Scan(&release, &f.Run, &f.Task, &f.Dispatch, &worker.Pool, &f.Epoch, &f.Attempt)
	}))
	apply := func() error { return db.Apply(ctx, worker, "result-1", f) }
	switch cfg.Phase {
	case "begin":
		stage(next, 1)
		_, err := db.Claim(ctx, worker, rand.Text(), f.Task, f.Dispatch)
		check(err)
	case "replay":
		selector = next
	case "activate", "redrive", "replacement", "late-result", "commit-exit", "resume", "adopt", "return":
		check(db.AdoptPack(ctx, p))
		check(db.CheckPack(ctx, p))
	case "stale", "ready-stale", "retired":
		_, err := db.Start(ctx, p, rand.Text(), release, rand.Text(), store.Object{"defect": false})
		for name, e := range map[string]error{"start": err, "tick": db.Tick(ctx, p), "expire": db.Expire(ctx, p), "apply": apply(), "reader": db.CheckPack(ctx, p)} {
			require(errors.Is(e, kernel.ErrConflict), "missing reader fence for "+name)
		}
	case "result":
		check(apply())
		check(apply())
		changed := f
		changed.Payload = store.Object{"text": "different"}
		require(errors.Is(db.Apply(ctx, worker, "result-1", changed), store.ErrReused), "changed result accepted")
		require(errors.Is(db.Apply(ctx, worker, "another-id", f), store.ErrStale), "second disposition accepted")
	case "settle":
		errs := make(chan error, 2)
		for range 2 {
			go func() { errs <- db.Tick(ctx, p) }()
		}
		for range 2 {
			check(<-errs)
		}
	case "restart":
		check(db.AdoptPack(ctx, p))
		check(apply())
		check(db.Tick(ctx, p))
		stage(old, 3)
	}
	fmt.Printf("%s %s %s %s\n", host, cfg.Phase, selector, plan.Digest())
}
