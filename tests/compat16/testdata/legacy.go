// Run only with replay.sh, against the pre-management 0.7.0 tree.
package main

import (
	"context"
	"crypto/rand"
	"example.com/tessora/examples/packs"
	"example.com/tessora/internal/store"
	"fmt"
	"github.com/jackc/pgx/v5/pgxpool"
	"os"
	"time"
)

func check(e error) {
	if e != nil {
		panic(e)
	}
}
func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	pool, e := pgxpool.New(ctx, "")
	check(e)
	defer pool.Close()
	pack, e := packs.Load("maintenance")
	check(e)
	db := store.Store{Pool: pool, ID: rand.Text, Pack: pack}
	p := store.Principal{Tenant: "acme", Namespace: "lab", Actor: "pilot"}
	graph, e := os.ReadFile(os.Args[1])
	check(e)
	plan, e := pack.Compile(graph)
	check(e)
	rel, e := db.Publish(ctx, p, rand.Text(), graph, plan.LockDigest())
	check(e)
	key := "inflight"
	if len(os.Args) == 3 {
		key = "misconfigured"
	}
	r, e := db.Start(ctx, p, rand.Text(), rel.ID, key, store.Object{"defect": false})
	check(e)
	if r.Status != "WAITING" || rel.Digest != plan.Digest() {
		panic("no barrier")
	}
	if key == "misconfigured" {
		fmt.Println("CONTROL old code can still write with a current login")
		return
	}
	fmt.Println("PASS 0.7.0 old reader WAITING", rel.Digest)
}
