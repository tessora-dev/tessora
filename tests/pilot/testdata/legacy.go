// This file is compiled only with the archived 0.7.0 modules.
package main

import (
	"context"
	"crypto/rand"
	"example.com/tessora/examples/packs"
	"example.com/tessora/internal/store"
	"fmt"
	"github.com/jackc/pgx/v5/pgxpool"
)

func phase(ctx context.Context, pool *pgxpool.Pool, mode string) {
	if mode == "denied" {
		need(sqlState(pool.Ping(ctx), "28000"), "expected LOGIN disabled")
		fmt.Println("denied")
		return
	}
	need(mode == "start", "unexpected legacy mode")
	pack, e := packs.Load("maintenance")
	check(e)
	db := store.Store{Pool: pool, ID: rand.Text, Pack: pack}
	p := store.Principal{Tenant: "acme", Namespace: "lab", Actor: "pilot"}
	plan, e := pack.Compile(graph)
	check(e)
	rel, e := db.Publish(ctx, p, rand.Text(), graph, plan.LockDigest())
	check(e)
	r, e := db.Start(ctx, p, rand.Text(), rel.ID, "inflight", store.Object{"defect": false})
	check(e)
	need(r.Status == "WAITING" && rel.Digest == plan.Digest(), "old barrier")
	conn, e := pool.Acquire(ctx)
	check(e)
	defer conn.Release()
	_, e = conn.Exec(ctx, "LISTEN cutover; SET application_name='old_ready'")
	check(e)
	// NOLOGIN alone leaves this session able to read the workflow.
	_, e = conn.Conn().WaitForNotification(ctx)
	check(e)
	var same bool
	_, e = conn.Exec(ctx, "SET wf.tenant='acme'; SET wf.ns='lab'")
	check(e)
	check(conn.QueryRow(ctx, "SELECT state='WAITING' FROM wf.runs WHERE id=$1", r.ID).Scan(&same))
	need(same, "old session lost too early")
	_, e = conn.Exec(ctx, "SET application_name='old_still_live'")
	check(e)
	_, e = conn.Conn().WaitForNotification(ctx)
	need(sqlState(e, "57P01"), "session termination not confirmed")
	fmt.Println("terminated")
}
