package main

import (
	"crypto/rand"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// The integration harness owns the cluster, including tessora_runtime.
// Create a second DB to exercise an actual R02 -> R03 job and restart.
func TestUpgrade(t *testing.T) {
	if os.Getenv("TESSORA_TEST_PG_CONTAINER") == "" {
		t.Skip("requires tests/integration.sh")
	}
	ctx := t.Context()
	cfg, err := pgxpool.ParseConfig(os.Getenv("TESSORA_TEST_ADMIN"))
	if err != nil {
		t.Fatal(err)
	}
	root, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	cfg = cfg.Copy()
	cfg.ConnConfig.Database = "upgrade" + rand.Text()
	if _, err = root.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{cfg.ConnConfig.Database}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	dir := "../../migrations"
	files, err := filepath.Glob(filepath.Join(dir, "00*.sql"))
	if err != nil || len(files) != 8 {
		t.Fatal("R02 migration set unavailable")
	}
	for _, file := range append([]string{"../../design/kernel.sql"}, files...) {
		data, e := os.ReadFile(file)
		if e != nil {
			t.Fatal(e)
		}
		sql := strings.Replace(string(data), "CREATE ROLE tessora_runtime NOLOGIN NOSUPERUSER NOBYPASSRLS;", "", 1)
		if _, e = pool.Exec(ctx, sql); e != nil {
			t.Fatal(file, e)
		}
	}
	if _, err = pool.Exec(ctx, "INSERT INTO wf.outbox(tenant,ns,id,subject,envelope) VALUES('acme','staging','old','notify.v1.acme.human','{}')"); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, "INSERT INTO wf.draft VALUES('acme','staging','old',7,'{}','legacy','{}',NULL,'author',now())"); err != nil {
		t.Fatal(err)
	}
	// Run the control job with the same non-superuser grants as the staging drill.
	grants, err := os.ReadFile("../../tests/staging/migration-grants.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, "CREATE ROLE migration NOLOGIN NOSUPERUSER NOBYPASSRLS;"+string(grants)); err != nil {
		t.Fatal(err)
	}
	jobCfg := cfg.Copy()
	jobCfg.ConnConfig.RuntimeParams["role"] = "migration"
	job, err := pgxpool.NewWithConfig(ctx, jobCfg)
	if err != nil {
		t.Fatal(err)
	}
	defer job.Close()
	for range 2 {
		if err = migrate(ctx, job, dir); err != nil {
			t.Fatal(err)
		}
		var count int
		if err = pool.QueryRow(ctx, "SELECT count(*) FROM wf.draft WHERE id='old' AND revision=7 AND digest='legacy' AND NOT EXISTS(SELECT FROM wf.workflow_version)").Scan(&count); err != nil || count != 1 {
			t.Fatal("changed draft or fabricated history", err)
		}
		var safe bool
		if err = job.QueryRow(ctx, `SELECT current_user='migration' AND relrowsecurity AND relforcerowsecurity
 AND has_table_privilege('tessora_runtime',oid,'SELECT')
 AND has_table_privilege('tessora_runtime',oid,'INSERT')
 AND NOT has_table_privilege('tessora_runtime',oid,'UPDATE,DELETE,TRUNCATE')
 FROM pg_class WHERE oid='wf.workflow_version'::regclass`).Scan(&safe); err != nil || !safe {
			t.Fatal("version permissions", err)
		}
		if err = job.QueryRow(ctx, `SELECT current_user='migration' AND relrowsecurity AND relforcerowsecurity
 AND has_table_privilege('tessora_runtime',oid,'SELECT')
 AND has_table_privilege('tessora_runtime',oid,'INSERT')
 AND NOT has_table_privilege('tessora_runtime',oid,'UPDATE,DELETE,TRUNCATE')
 FROM pg_class WHERE oid='wf.pack_event'::regclass`).Scan(&safe); err != nil || !safe {
			t.Fatal("pack event permissions", err)
		}
		if err = pool.QueryRow(ctx, "SELECT count(*) FROM wf.outbox WHERE id='old' AND traceparent='' AND tracestate='' AND published_at IS NULL").Scan(&count); err != nil || count != 1 {
			t.Fatal("lost old publication", err)
		}
	}
	ledger := func() (n, adopted int) {
		t.Helper()
		if e := pool.QueryRow(ctx, "SELECT count(*),count(*) FILTER(WHERE adopted) FROM wf_meta.migration").Scan(&n, &adopted); e != nil {
			t.Fatal(e)
		}
		return
	}
	// Every step before the ledger is adopted. The ledger and every later
	// step record themselves.
	steps, err := filepath.Glob(filepath.Join(dir, "[0-9][0-9][0-9]_*.sql"))
	if err != nil {
		t.Fatal(err)
	}
	recorded := ledgerVersion
	for _, step := range steps {
		if version, e := strconv.Atoi(filepath.Base(step)[:3]); e != nil {
			t.Fatal(e)
		} else if version > ledgerVersion {
			recorded++
		}
	}
	if n, adopted := ledger(); n != recorded || adopted != ledgerVersion-1 {
		t.Fatal("ledger", n, adopted)
	}
	// Later steps need only a file. They run once, in order, and must record themselves.
	next := t.TempDir()
	write := func(name, sql string) {
		t.Helper()
		if e := os.WriteFile(filepath.Join(next, name), []byte(sql), 0600); e != nil {
			t.Fatal(e)
		}
	}
	write("036_ledger.sql", "SELECT 1/0")
	write("901_first.sql", "BEGIN;CREATE TABLE wf_meta.first(id int);INSERT INTO wf_meta.migration(version,name) VALUES(901,'first');COMMIT;")
	write("902_second.sql", "BEGIN;INSERT INTO wf_meta.first VALUES(902);INSERT INTO wf_meta.migration(version,name) VALUES(902,'second');COMMIT;")
	for range 2 {
		if err = migrate(ctx, job, next); err != nil {
			t.Fatal(err)
		}
	}
	var rows int
	if err = job.QueryRow(ctx, "SELECT count(*) FROM wf_meta.first").Scan(&rows); err != nil || rows != 1 {
		t.Fatal("step repeated or lost", rows, err)
	}
	write("903_silent.sql", "SELECT 1")
	if err = migrate(ctx, job, next); err == nil || !strings.Contains(err.Error(), "did not record itself") {
		t.Fatal("unrecorded step accepted", err)
	}
	if err = os.Remove(filepath.Join(next, "903_silent.sql")); err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(filepath.Join(next, "902_second.sql"), filepath.Join(next, "902_other.sql")); err != nil {
		t.Fatal(err)
	}
	if err = migrate(ctx, job, next); err == nil || !strings.Contains(err.Error(), "is recorded as second") {
		t.Fatal("diverged history accepted", err)
	}
	if n, _ := ledger(); n != recorded+2 {
		t.Fatal("ledger", n)
	}
}
