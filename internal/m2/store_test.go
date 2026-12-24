package m2

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"testing"

	"example.com/tessora/internal/verify"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func check(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}
func expect(t *testing.T, e error, state string) {
	t.Helper()
	var db *pgconn.PgError
	if !errors.As(e, &db) || db.Code != state {
		t.Fatalf("expected %s got %v", state, e)
	}
}

type lab struct {
	t          *testing.T
	ctx        context.Context
	admin      *pgx.Conn
	f          map[string][]byte
	cfg        *pgx.ConnConfig
	pw         map[string]string
	clients    map[string]store
	historical bool
	cli        string
}

func (l *lab) conn(name string) *pgx.Conn {
	c := l.cfg.Copy()
	c.User = name
	c.Password = l.pw[name]
	if c.Database == "postgres" {
		c.Database = "isolated"
	}
	db, e := pgx.ConnectConfig(l.ctx, c)
	check(l.t, e)
	l.t.Cleanup(func() { db.Close(context.Background()) })
	return db
}
func (l *lab) client(role string) store { return store{l.conn("svc_" + role), role, "company", "demo"} }
func (l *lab) run(role string, fn func(*transaction) error) error {
	if l.historical {
		tx, err := l.clients[role].scoped(l.ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback(l.ctx)
		if err = fn(tx); err != nil {
			return err
		}
		return tx.Commit(l.ctx)
	}
	return l.clients[role].with(l.ctx, fn)
}
func (l *lab) sql(role, q string, args ...any) error {
	return l.run(role, func(tx *transaction) error { return tx.exec(q, args...) })
}
func TestProfile(t *testing.T) {
	if os.Getenv("M2_TEST_ADMIN") == "" {
		t.Skip("tests/m2.sh")
	}
	root := os.Getenv("TESSORA_VERIFY_ROOT")
	f, e := verify.ProfileFiles(root)
	check(t, e)
	cfg, e := pgx.ParseConfig(os.Getenv("M2_TEST_ADMIN"))
	check(t, e)
	if cfg.Host != "127.0.0.1" || cfg.User != "postgres" || cfg.Database != "postgres" || cfg.Port == 5432 || len(cfg.Password) != 48 {
		t.Fatal("requires isolated tests/m2.sh cluster")
	}
	ctx := t.Context()
	admin, e := pgx.ConnectConfig(ctx, cfg)
	check(t, e)
	defer admin.Close(context.Background())
	l := &lab{t, ctx, admin, f, cfg, map[string]string{}, map[string]store{}, false, ""}
	exec := func(q string) { _, e := admin.Exec(ctx, q); check(t, e) }
	for _, name := range roles {
		login := "svc_" + name
		l.pw[login] = rand.Text()
		exec(fmt.Sprintf("create role m2_%s nologin nobypassrls;create role %s login noinherit nobypassrls password '%s';grant m2_%s to %s with inherit false,set true", name, login, l.pw[login], name, login))
	}
	l.pw["installer"] = rand.Text()
	exec("create role m2_head nologin nobypassrls;create role installer login noinherit nobypassrls password '" + l.pw["installer"] + "';grant m2_head to installer with inherit false,set true")
	defer admin.Exec(ctx, "revoke m2_head from installer;alter role installer nologin")
	exec("create database isolated owner installer")
	owner := l.conn("installer")
	check(t, install(ctx, owner, root, true))
	var empty bool
	check(t, owner.QueryRow(ctx, "select to_regnamespace('tessora_m2') is null and to_regnamespace('tessora_dynamic') is null and to_regnamespace('tessora_registry') is null").Scan(&empty))
	if !empty {
		t.Fatal("rollback")
	}
	check(t, owner.Close(ctx))
	l.migrateCLI("install", "isolated")
	l.migrateCLI("rehearse", "isolated")
	owner = l.conn("installer")
	if e = install(ctx, owner, root, false); e != denied {
		t.Fatalf("nonempty installation not refused: %v", e)
	}
	l.f7Baseline()
	exec("revoke m2_head from installer;alter role installer nologin")
	check(t, owner.Close(ctx))
	for _, name := range roles {
		l.clients[name] = l.client(name)
	}
	var server string
	check(t, admin.QueryRow(ctx, "show server_version").Scan(&server))
	t.Log("server", server)
	l.audit()
	l.seed()
	foreign := l.clients["case"]
	for _, scope := range [][2]string{{"other", "demo"}, {"company", "other"}} {
		foreign.tenant, foreign.ns = scope[0], scope[1]
		check(t, foreign.with(ctx, func(tx *transaction) error {
			var count int
			if e := tx.row("select count(*) from cases").Scan(&count); e != nil {
				return e
			}
			if count != 0 {
				t.Fatal("foreign cases visible")
			}
			return nil
		}))
	}
	t.Log("same login, changed tenant or namespace saw zero cases")

	l.integrity()
	l.directRace()
	l.budget()
	l.probes()
	l.registry()
	l.human()
	l.waveE()
}
func (l *lab) audit() {
	t := l.t
	db := l.clients["audit"].db
	var ok bool
	check(t, db.QueryRow(l.ctx, `select (select count(*)=55 and bool_and(c.relrowsecurity and c.relforcerowsecurity) from pg_class c join pg_namespace n on n.oid=c.relnamespace where nspname like 'tessora%' and relkind='r')
 and not pg_has_role('installer','m2_head','MEMBER') and not has_schema_privilege('m2_head','tessora_m2','CREATE')
 and (select pg_get_userbyid(proowner)='m2_head' and not has_function_privilege('public',oid,'execute') from pg_proc where proname='journal_head')`).Scan(&ok))
	if !ok {
		t.Fatal("role or RLS drift")
	}
	rows, e := db.Query(l.ctx, `select nspname,relname,attname,array(select rolname from pg_roles where rolname like 'm2_%' and has_column_privilege(oid,c.oid,a.attnum,'UPDATE') order by 1)::text
 from pg_attribute a join pg_class c on c.oid=a.attrelid join pg_namespace n on n.oid=c.relnamespace
 where nspname like 'tessora%' and c.relkind='r' and a.attnum>0 and not a.attisdropped`)
	check(t, e)
	var cols []map[string]string
	check(t, json.Unmarshal(l.f["engineering/acceptance/column-authority.json"], &cols))
	want := map[string]string{}
	for _, v := range cols {
		want[v["schema_name"]+"."+v["table_name"]+"."+v["column_name"]] = v["update_roles"]
	}
	for rows.Next() {
		var a, b, c, d string
		check(t, rows.Scan(&a, &b, &c, &d))
		k := a + "." + b + "." + c
		if want[k] != d {
			t.Fatalf("column %s expected %q got %s", k, want[k], d)
		}
		delete(want, k)
	}
	check(t, rows.Err())
	if len(want) != 0 {
		t.Fatal("missing columns", len(want))
	}
	for name, c := range l.clients {
		_, e = c.db.Exec(l.ctx, "select * from tessora_m2.cases")
		expect(t, e, "42501")
		var safe bool
		check(t, c.db.QueryRow(l.ctx, `select not rolsuper and not rolbypassrls and not rolinherit
 and (select count(*)=1 and bool_and(roleid=to_regrole($1) and set_option and not inherit_option) from pg_auth_members where member=r.oid)
 and not exists(select from pg_class c join pg_namespace n on n.oid=c.relnamespace
 where nspname like 'tessora%' and relkind='r' and has_table_privilege(to_regrole($1),c.oid,'DELETE'))
 from pg_roles r where rolname=session_user`, "m2_"+name).Scan(&safe))
		if !safe {
			t.Fatal("unsafe service grants", name)
		}
		check(t, l.run(name, func(tx *transaction) error { return nil }))
	}
	t.Log("rollback + install, 55 forced RLS tables,", len(cols), "column grants and 10 role switches")
}
