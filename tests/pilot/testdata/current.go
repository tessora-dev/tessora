package main

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"time"

	"example.com/tessora/examples/packs"
	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/store"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var p = store.Principal{Tenant: "acme", Namespace: "lab", Actor: "pilot"}

// A populated control for each scope avoids treating an empty table as isolation.
func isolate(ctx context.Context, pool *pgxpool.Pool, tenant, ns string) {
	tx, e := pool.Begin(ctx)
	check(e)
	defer tx.Rollback(ctx)
	_, e = tx.Exec(ctx, "SELECT set_config('wf.tenant',$1,true),set_config('wf.ns',$2,true)", tenant, ns)
	check(e)
	var count int
	check(tx.QueryRow(ctx, "SELECT count(*) FROM wf.quarantine").Scan(&count))
	own := tenant == p.Tenant && ns == p.Namespace
	need((own && count == 1) || (!own && count == 0), "wrong visible rows")
	_, e = tx.Exec(ctx, "INSERT INTO wf.quarantine(tenant,ns,source,id,digest) VALUES($1,$2,'pilot','write','probe')", tenant, ns)
	if own {
		check(e)
	} else {
		need(sqlState(e, "42501"), "missing scope denial")
	}
}

func phase(ctx context.Context, pool *pgxpool.Pool, mode string) {
	if mode == "offline" || mode == "offline-recovery" {
		need(sqlState(pool.Ping(ctx), "42501"), "CONNECT not blocked")
		fmt.Println("offline")
		return
	}
	cat, e := packs.Catalog()
	check(e)
	a, e := cat.Load("maintenance@1.0.0")
	check(e)
	db := store.Store{Pool: pool, ID: rand.Text, Pack: a, PackCatalog: cat}
	check(db.CheckBinding(ctx, p, login))
	if login == "recovery" {
		op := p
		op.Actor, op.Role = login, login
		var expected string
		if mode != "seal" {
			_, e = fmt.Scanln(&expected)
			check(e)
			need(len(expected) == 64, "missing seal")
		}
		receipt, err := db.PureCheckpoint(ctx, op, "pilot", expected)
		switch mode {
		case "seal":
			check(err)
			fmt.Println(receipt)
		case "activate":
			if errors.Is(err, store.ErrDenied) {
				fmt.Println("lost")
				return
			}
			check(err)
			need(receipt == expected, "unexpected digest")
			fmt.Println("won")
		case "retry":
			need(errors.Is(err, store.ErrAlreadyActive), "missing receipt")
			fmt.Println("already")
		default:
			panic("unknown recovery mode")
		}
		return
	}
	if mode == "probe" {
		isolate(ctx, pool, "acme", "lab")
		isolate(ctx, pool, "acme", "other")
		isolate(ctx, pool, "other", "lab")
		fmt.Println("isolated")
		return
	}
	if mode == "app" {
		scoped(ctx, pool, func(tx pgx.Tx) error { _, err := tx.Exec(ctx, "SELECT wf.index_chains()"); return err })
		wrong := db
		wrong.Pack, e = cat.Load("procurement")
		check(e)
		need(errors.Is(wrong.AdoptPack(ctx, p), kernel.ErrConflict), "unrelated reader")
		check(db.AdoptPack(ctx, p))
	}
	if mode == "fenced" {
		need(errors.Is(db.CheckPack(ctx, p), store.ErrDenied), "unsealed reader")
		var release string
		scoped(ctx, pool, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, "SELECT release_id FROM wf.runs WHERE business_key='inflight'").Scan(&release)
		})
		_, e = db.Start(ctx, p, rand.Text(), release, "forbidden", store.Object{"defect": false})
		need(errors.Is(e, store.ErrDenied), "sealed start")
		fmt.Println("fenced")
		return
	}
	check(db.CheckPack(ctx, p))
	var release string
	switch mode {
	case "app":
		release = complete(ctx, db, "inflight", nil)
		launch(ctx, db, release, "upgrade")
	case "pack":
		next := db
		next.Pack, e = cat.Load("maintenance@1.1.0")
		check(e)
		stage(ctx, db, next, 1)
		release = complete(ctx, next, "upgrade", &db)
		stage(ctx, next, db, 3)
		need(errors.Is(next.CheckPack(ctx, p), kernel.ErrConflict), "superseded reader")
		launch(ctx, db, release, "rollback")
	case "finish":
		complete(ctx, db, "rollback", nil)
	default:
		panic("unknown phase")
	}
	fmt.Println("ok")
}

func launch(ctx context.Context, db store.Store, release, key string) {
	run, e := db.Start(ctx, p, rand.Text(), release, key, store.Object{"defect": false})
	check(e)
	need(run.Status == "WAITING", "missing call")
}

func stage(ctx context.Context, from, to store.Store, rev int64) {
	s, e := from.NewSession(ctx, p, "https://fixture.invalid", "pilot", time.Now().Add(time.Hour))
	check(e)
	m := to.Pack.Manifest()
	_, e = from.ManagePacks(ctx, p, store.Credentials{Token: s.Token, CSRF: s.CSRF, CookieWrite: true}, rand.Text(), store.PackCommand{Action: "stage", Revision: rev, Target: m.Selector, Pin: m.Digest})
	check(e)
	check(to.AdoptPack(ctx, p))
}

func scoped(ctx context.Context, pool *pgxpool.Pool, fn func(pgx.Tx) error) {
	check(pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "SET LOCAL wf.tenant='acme'; SET LOCAL wf.ns='lab'")
		if err != nil {
			return err
		}
		return fn(tx)
	}))
}

func complete(ctx context.Context, db store.Store, key string, stale *store.Store) string {
	var root, release, digest string
	var f store.Result
	worker := p
	worker.Actor = "echo-fixture"
	scoped(ctx, db.Pool, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT r.id,r.release_id,x.digest,t.run_id,t.id,t.dispatch_id,t.pool FROM wf.runs r
 JOIN wf.children c ON (c.tenant,c.ns,c.run_id)=(r.tenant,r.ns,r.id)
 JOIN wf.tasks t ON (t.tenant,t.ns,t.run_id)=(c.tenant,c.ns,c.child_id)
 JOIN wf.releases x ON (x.tenant,x.ns,x.id)=(r.tenant,r.ns,r.release_id)
 WHERE r.business_key=$1 AND r.state='WAITING' AND t.state='QUEUED' AND wf.chain_complete()`, key).Scan(&root, &release, &digest, &f.Run, &f.Task, &f.Dispatch, &worker.Pool)
	})
	plan, e := db.Pack.Compile(graph)
	check(e)
	need(plan.Digest() == digest, "release drift")
	if stale != nil {
		need(errors.Is(stale.Tick(ctx, p), kernel.ErrConflict), "stale Tick")
		_, e = stale.Claim(ctx, worker, rand.Text(), f.Task, f.Dispatch)
		need(errors.Is(e, kernel.ErrConflict), "stale claim")
	}
	lease, e := db.Claim(ctx, worker, rand.Text(), f.Task, f.Dispatch)
	check(e)
	f.Attempt, f.Epoch, f.Status, f.Payload = lease.Attempt, lease.Epoch, "success", store.Object{"text": "abc"}
	check(db.Apply(ctx, worker, key, f))
	check(db.Apply(ctx, worker, key, f))
	need(errors.Is(db.Apply(ctx, worker, rand.Text(), f), store.ErrStale), "late result accepted")
	check(db.Tick(ctx, p))
	check(db.Tick(ctx, p))
	r, e := db.Get(ctx, p, root)
	check(e)
	need(r.Status == "COMPLETED", "unfinished root")
	return release
}
