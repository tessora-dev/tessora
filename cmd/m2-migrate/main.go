// Command m2-migrate is a one-shot tool for disposable local fixtures.
package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"strconv"
	"time"

	"example.com/tessora/internal/m2"
	"github.com/jackc/pgx/v5"
)

func main() {
	// Only this standalone process. Never let pgx consume PG* settings,
	// service files, extra hosts, session options or ambient passwords.
	os.Clearenv()
	info, err := os.Stdin.Stat()
	if err != nil || info.Mode()&os.ModeCharDevice != 0 || !run(os.Args[1:], os.Stdin, os.Stdout, execute) {
		fmt.Fprintln(os.Stderr, "M2 migration refused or incomplete. Keep target fenced and verify state before retry.")
		os.Exit(1)
	}
	fmt.Println("M2/060+001 migration complete")
}

type target struct {
	action, database, root string
	port                   uint16
}

func parse(args []string) (target, bool) {
	if len(args) != 5 || args[1] != "--disposable-loopback" || args[4] == "" {
		return target{}, false
	}
	switch args[0] {
	case "install", "upgrade", "rehearse":
	default:
		return target{}, false
	}
	if args[2] != "isolated" && args[2] != "baseline" {
		return target{}, false
	}
	p, err := strconv.ParseUint(args[3], 10, 16)
	if err != nil || p < 1024 || p == 5432 || strconv.FormatUint(p, 10) != args[3] {
		return target{}, false
	}
	return target{args[0], args[2], args[4], uint16(p)}, true
}

type operation func(target, string, *bufio.Reader, io.Writer) bool

func run(args []string, in io.Reader, out io.Writer, op operation) bool {
	t, ok := parse(args)
	if !ok {
		return false
	}
	r := bufio.NewReaderSize(in, 1024)
	line, err := r.ReadSlice('\n')
	if err != nil || len(line) < 2 {
		return false
	}
	for _, b := range line[:len(line)-1] {
		if b < 33 || b > 126 {
			return false
		}
	}
	return op(t, string(line[:len(line)-1]), r, out)
}

func config(t target, password string) (*pgx.ConnConfig, error) {
	// A nonempty placeholder prevents .pgpass lookup. Never parse the secret.
	c, err := pgx.ParseConfig("host=127.0.0.1 user=installer password=unused passfile=/dev/null sslmode=disable connect_timeout=5")
	if err != nil {
		return nil, err
	}
	c.Port, c.Database, c.Password = t.port, t.database, password
	c.RuntimeParams["search_path"] = "public"
	return c, nil
}

const ownerCheck = `select current_database()=$1 and current_user='installer'
 and session_user=current_user and current_setting('server_version_num')::int between 160000 and 169999
 and r.rolcanlogin and not (r.rolsuper or r.rolbypassrls or r.rolcreatedb
 or r.rolcreaterole or r.rolreplication or r.rolinherit)
 and not exists (select from pg_auth_members m join pg_roles g on g.oid=m.roleid
 where m.member=r.oid and (g.rolname<>'m2_head' or m.admin_option or m.inherit_option
 or g.rolsuper or g.rolbypassrls or g.rolcreatedb or g.rolcreaterole or g.rolreplication
 or g.rolcanlogin or exists(select from pg_auth_members where member=g.oid)))
 from pg_database d join pg_roles r on r.oid=d.datdba
 where d.datname=current_database() and r.rolname=current_user`

func execute(t target, password string, in *bufio.Reader, out io.Writer) bool {
	cfg, err := config(t, password)
	if err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return false
	}
	defer c.Close(context.Background())
	var safe bool
	if c.QueryRow(ctx, ownerCheck, t.database).Scan(&safe) != nil || !safe {
		return false
	}
	apply := func(fn func(context.Context, *pgx.Conn, string) error) bool {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		return fn(ctx, c, t.root) == nil
	}
	switch t.action {
	case "install":
		return apply(m2.Install)
	case "upgrade":
		return apply(m2.Upgrade)
	case "rehearse":
		return rehearse(in, out, func() bool { return apply(m2.Withdraw) }, func() bool { return apply(m2.Upgrade) })
	}
	return false
}

func rehearse(in *bufio.Reader, out io.Writer, withdraw, upgrade func() bool) bool {
	if _, err := fmt.Fprintln(out, "Owner connected. Fence and drain target, then send OFFLINE."); err != nil {
		return false
	}
	line, err := in.ReadSlice('\n')
	if err != nil || string(line) != "OFFLINE\n" || !withdraw() {
		return false
	}
	return upgrade()
}
