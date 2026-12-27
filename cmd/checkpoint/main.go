// Command checkpoint runs with a dedicated, scope-bound recovery login.
// A transport failure must never cause the operator to print a DSN.
package main

import (
	"context"
	"crypto/rand"
	"example.com/tessora/internal/store"
	"fmt"
	"github.com/jackc/pgx/v5/pgxpool"
	"os"
	"time"
)

func main() {
	args := os.Args
	if (len(args) != 5 || args[1] != "seal") && (len(args) != 6 || args[1] != "resume" || len(args[5]) != 64) {
		fmt.Fprintln(os.Stderr, "usage: checkpoint seal tenant ns epoch | checkpoint resume tenant ns epoch sha256")
		os.Exit(2)
	}
	if run(args) != nil {
		fmt.Fprintln(os.Stderr, "checkpoint failed, keep cell isolated")
		os.Exit(1)
	}
}
func run(args []string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	dsn := os.Getenv("TESSORA_CHECKPOINT_DATABASE")
	if dsn == "" {
		return store.ErrDenied
	}
	pool, e := pgxpool.New(ctx, dsn)
	if e != nil {
		return e
	}
	defer pool.Close()
	db := store.Store{Pool: pool, ID: rand.Text}
	p := store.Principal{Tenant: args[2], Namespace: args[3], Actor: "recovery", Role: "recovery"}
	if e = db.CheckBinding(ctx, p, "recovery"); e != nil {
		return e
	}
	expected := ""
	if len(args) == 6 {
		expected = args[5]
	}
	digest, e := db.PureCheckpoint(ctx, p, args[4], expected)
	if e != nil {
		return e
	}
	_, e = fmt.Println(digest)
	return e
}
