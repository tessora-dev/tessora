// A new reader using only the replacement login.
package main

import (
	"context"
	"crypto/rand"
	"errors"
	"example.com/tessora/examples/packs"
	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/store"
	"fmt"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"os"
	"time"
)

func check(e error) {
	if e != nil {
		panic(e)
	}
}
func need(b bool, msg string) {
	if !b {
		panic(msg)
	}
}
func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	pool, e := pgxpool.New(ctx, "")
	check(e)
	defer pool.Close()
	cat, e := packs.Catalog()
	check(e)
	a, e := cat.Load("maintenance@1.0.0")
	check(e)
	b, e := cat.Load("maintenance@1.1.0")
	check(e)
	old := store.Store{Pool: pool, ID: rand.Text, Pack: a, PackCatalog: cat}
	next := old
	next.Pack = b
	p := store.Principal{Tenant: "acme", Namespace: "lab", Actor: "pilot"}
	check(old.CheckBinding(ctx, p, "newreader"))
	var root, id, digest string
	var f store.Result
	w := p
	w.Actor = "echo-fixture"
	check(pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "SET LOCAL wf.tenant='acme'; SET LOCAL wf.ns='lab'; SELECT wf.index_chains()")
		if err != nil {
			return err
		}
		return tx.QueryRow(ctx, `SELECT r.id,r.release_id,x.digest,t.run_id,t.id,t.dispatch_id,t.pool FROM wf.runs r JOIN wf.children c ON c.tenant=r.tenant AND c.ns=r.ns AND c.run_id=r.id JOIN wf.tasks t ON t.tenant=r.tenant AND t.ns=r.ns AND t.run_id=c.child_id JOIN wf.releases x ON x.id=r.release_id AND x.tenant=r.tenant AND x.ns=r.ns WHERE r.business_key='inflight' AND r.state='WAITING' AND t.state='QUEUED' AND wf.chain_complete()`).Scan(&root, &id, &digest, &f.Run, &f.Task, &f.Dispatch, &w.Pool)
	}))
	graph, e := os.ReadFile(os.Args[1])
	check(e)
	for _, reader := range []store.Store{old, next} {
		plan, e := reader.Pack.Compile(graph)
		check(e)
		need(plan.Digest() == digest, "digest changed")
	}
	wrong := old
	wrong.Pack, e = cat.Load("procurement")
	check(e)
	need(errors.Is(wrong.AdoptPack(ctx, p), kernel.ErrConflict), "unrelated pack accepted")
	check(old.AdoptPack(ctx, p))
	stage := func(db, other store.Store, rev int64) {
		s, err := db.NewSession(ctx, p, "https://fixture.invalid", "pilot", time.Now().Add(time.Hour))
		check(err)
		m := other.Pack.Manifest()
		_, err = db.ManagePacks(ctx, p, store.Credentials{Token: s.Token, CSRF: s.CSRF, CookieWrite: true}, rand.Text(), store.PackCommand{Action: "stage", Revision: rev, Target: m.Selector, Pin: m.Digest})
		check(err)
	}
	stage(old, next, 1)
	check(next.AdoptPack(ctx, p))
	totals := func() (v [3]int) {
		check(pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, "SET LOCAL wf.tenant='acme'; SET LOCAL wf.ns='lab'")
			if err != nil {
				return err
			}
			return tx.QueryRow(ctx, "SELECT (SELECT count(*) FROM wf.history),(SELECT count(*) FROM wf.attempts),(SELECT count(*) FROM wf.outputs)").Scan(&v[0], &v[1], &v[2])
		}))
		return
	}
	before := totals()
	need(before[0] > 0 && before[1] == 0 && before[2] == 0, "inflight baseline")
	need(errors.Is(old.Tick(ctx, p), kernel.ErrConflict), "stale timer allowed")
	_, e = old.Claim(ctx, w, rand.Text(), f.Task, f.Dispatch)
	need(errors.Is(e, kernel.ErrConflict), "stale worker allowed")
	need(before == totals(), "stale caller changed evidence")
	lease, e := next.Claim(ctx, w, rand.Text(), f.Task, f.Dispatch)
	check(e)
	f.Attempt = lease.Attempt
	f.Epoch = lease.Epoch
	f.Status = "success"
	f.Payload = store.Object{"text": "abc"}
	check(next.Apply(ctx, w, "result-1", f))
	applied := totals()
	check(next.Apply(ctx, w, "result-1", f))
	need(errors.Is(next.Apply(ctx, w, "another-key", f), store.ErrStale), "duplicate did not return stale")
	need(totals() == applied, "duplicate changed evidence")
	fmt.Println("PASS stale claims, same key replay and different key refusal preserve history, attempts and outputs")
	check(next.Tick(ctx, p))
	check(next.Tick(ctx, p))
	r, e := next.Get(ctx, p, root)
	check(e)
	need(r.Status == "COMPLETED", "legacy did not finish")
	fmt.Println("PASS 0.33.0 wrong reader refused, stale Tick and Claim refused, resumed and completed", digest)
	stage(next, old, 3)
	check(old.AdoptPack(ctx, p))
	need(errors.Is(next.CheckPack(ctx, p), kernel.ErrConflict), "new reader still active")
	after, e := old.Get(ctx, p, root)
	check(e)
	need(after == r, "terminal changed")
	_, e = old.History(ctx, p, root)
	check(e)
	r2, e := old.Start(ctx, p, rand.Text(), id, "rollback", store.Object{"defect": true})
	check(e)
	need(r2.Status == "WAITING", "reader downgrade failed")
	fmt.Println("PASS managed pack downgrade 1.1.0 to 1.0.0, terminal stable and legacy release usable")
}
