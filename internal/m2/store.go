// Package m2 implements the isolated M2 profile. It never opens the
// kernel store and never falls back to the legacy ledger.
package m2

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"

	"example.com/tessora/internal/native"
	"example.com/tessora/internal/verify"
	"github.com/jackc/pgx/v5"
)

type obj = map[string]any

var roles = []string{"registry", "case", "agent", "audit", "funding", "metering", "directory", "catalog", "planner", "scheduler"}
var order = []string{"storage/050-profile.sql", "registry/storage/053-registry.sql", "dynamic/storage/054-dynamic.sql", "storage/055-integrity.sql", "storage/060-engineering.sql"}
var denied = errors.New("M2 authority denied")

func install(ctx context.Context, c *pgx.Conn, root string, rollback bool) error {
	f, e := verify.ProfileFiles(root)
	if e != nil {
		return e
	}
	tx, e := c.Begin(ctx)
	if e != nil {
		return e
	}
	defer tx.Rollback(ctx)
	var safe bool
	if e = tx.QueryRow(ctx, `select not rolsuper and not rolbypassrls and current_user=session_user and pg_get_userbyid(datdba)=current_user and not exists(select from pg_namespace where nspname not like 'pg_%' and nspname not in ('public','information_schema'))
 and not exists(select from pg_class where relnamespace='public'::regnamespace) from pg_roles,pg_database where rolname=current_user and datname=current_database()`).Scan(&safe); e != nil {
		return e
	}
	if !safe {
		return denied
	}
	for _, name := range order {
		if _, e = tx.Exec(ctx, string(f[name])); e != nil {
			return fmt.Errorf("%s: %w", name, e)
		}
	}
	if e = applyF7(ctx, tx); e != nil {
		return e
	}
	if rollback {
		return tx.Rollback(ctx)
	}
	return tx.Commit(ctx)
}

type store struct {
	db               *pgx.Conn
	role, tenant, ns string
}
type transaction struct {
	pgx.Tx
	ctx context.Context
	store
}

func (t *transaction) exec(q string, args ...any) error  { _, e := t.Exec(t.ctx, q, args...); return e }
func (t *transaction) row(q string, args ...any) pgx.Row { return t.QueryRow(t.ctx, q, args...) }
func (s store) begin(ctx context.Context) (*transaction, error) {
	t, err := s.scoped(ctx)
	if err != nil {
		return nil, err
	}
	if err = requireF7(ctx, t.Tx); err != nil {
		t.Rollback(ctx)
		return nil, err
	}
	return t, nil
}

func (s store) scoped(ctx context.Context) (*transaction, error) {
	fixed := ""
	for _, name := range roles {
		if s.role == name {
			fixed = "m2_" + name
		}
	}
	if fixed == "" || s.tenant == "" || s.ns == "" {
		return nil, denied
	}
	tx, e := s.db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if e != nil {
		return nil, e
	}
	t := &transaction{tx, ctx, s}
	var role, login string
	if e = t.exec("set local role " + pgx.Identifier{fixed}.Sanitize()); e == nil {
		e = t.row("select current_user,session_user").Scan(&role, &login)
	}
	if e == nil && (role != fixed || login != "svc_"+s.role) {
		e = denied
	}
	if e == nil {
		e = t.exec("select set_config('m2.tenant',$1,true),set_config('m2.ns',$2,true)", s.tenant, s.ns)
	}
	if e == nil {
		e = t.exec("set local search_path=pg_catalog,tessora_m2; set local lock_timeout='2s'")
	}
	if e != nil {
		tx.Rollback(ctx)
		return nil, e
	}
	return t, nil
}
func (s store) with(ctx context.Context, fn func(*transaction) error) error {
	t, e := s.begin(ctx)
	if e != nil {
		return e
	}
	defer t.Rollback(ctx)
	if e = fn(t); e != nil {
		return e
	}
	return t.Commit(ctx)
}
func (t *transaction) lock(shared bool, domain string, parts ...string) error {
	key := native.Digest(append([]string{domain, t.tenant, t.ns}, parts...))
	b, _ := hex.DecodeString(key[7:23])
	q := "select pg_advisory_xact_lock($1,$2)"
	if shared {
		q = "select pg_advisory_xact_lock_shared($1,$2)"
	}
	return t.exec(q, int32(binary.BigEndian.Uint32(b)), int32(binary.BigEndian.Uint32(b[4:])))
}
