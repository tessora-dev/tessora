// Test-only client built twice against the two respective engine revisions.
package main

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed flow.yaml
var graph []byte

// Fixed by the build, never selected by the workflow or a request.
var login string

func check(err error) {
	if err != nil {
		panic(err)
	}
}

func need(ok bool, reason string) {
	if !ok {
		panic(reason)
	}
}

func sqlState(err error, state string) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == state
}

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	need(len(os.Args) == 3, "phase and database required")
	cfg, e := pgxpool.ParseConfig("host=cell sslmode=disable connect_timeout=5")
	check(e)
	cfg.ConnConfig.Database = os.Args[2]
	cfg.ConnConfig.User = login
	cfg.MaxConns = 1
	var secret string
	_, e = fmt.Fscanln(os.Stdin, &secret)
	check(e)
	need(len(secret) == 48, "missing private input")
	cfg.ConnConfig.Password = secret
	pool, e := pgxpool.NewWithConfig(ctx, cfg)
	check(e)
	defer pool.Close()
	phase(ctx, pool, os.Args[1])
}
