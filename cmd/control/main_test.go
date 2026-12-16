package main

import (
	"crypto/rand"
	"os"
	"path/filepath"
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
	for range 2 {
		if err = migrate(ctx, pool, dir); err != nil {
			t.Fatal(err)
		}
		var count int
		if err = pool.QueryRow(ctx, "SELECT count(*) FROM wf.outbox WHERE id='old' AND traceparent='' AND tracestate='' AND published_at IS NULL").Scan(&count); err != nil || count != 1 {
			t.Fatal("lost old publication", err)
		}
	}
}
