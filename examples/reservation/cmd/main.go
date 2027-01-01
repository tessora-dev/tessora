// Command reservation drives a single pre-approved fixture operation at a time.
// No HTTP listener, worker identity, private key or real provider is involved.
package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"example.com/tessora/examples/reservation"
	"example.com/tessora/internal/bpm"
	"example.com/tessora/internal/registry"
	"example.com/tessora/internal/store"
	"example.com/tessora/sdk/go/effect"
	"github.com/gowebpki/jcs"
	"github.com/jackc/pgx/v5/pgxpool"
)

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	out, err := run(ctx, os.Args[1:], os.Stdin)
	if err != nil || json.NewEncoder(os.Stdout).Encode(out) != nil {
		os.Stderr.WriteString("Reservation example stopped. Inspect progress before acting.\n")
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, in io.Reader) (any, error) {
	if len(args) < 1 {
		return nil, store.ErrDenied
	}
	var steps []effect.Step
	if args[0] == "digest" || args[0] == "prepare" {
		raw, e := io.ReadAll(io.LimitReader(in, 65537))
		if e != nil || len(raw) > 65536 || json.Unmarshal(raw, &steps) != nil || len(steps) == 0 || len(steps) > 32 {
			return nil, store.ErrDenied
		}
		// Require the supplied object to match the entire typed plan.
		// Canonicalization also rejects duplicate fields.
		input, e := jcs.Transform(raw)
		digest, de := registry.Digest(steps)
		if e != nil || de != nil || fmt.Sprintf("%x", sha256.Sum256(input)) != digest {
			return nil, store.ErrDenied
		}
		for _, s := range steps {
			if !s.Forward.Valid() || s.Forward.Provider != reservation.Version || s.Undo != nil && (!s.Undo.Valid() || s.Undo.Provider != reservation.Version) {
				return nil, store.ErrDenied
			}
		}
		if args[0] == "digest" {
			return digest, nil
		}
	}
	if len(args) != 2 && !(len(args) == 3 && (args[0] == "advance" || args[0] == "seal")) {
		return nil, store.ErrDenied
	}
	dir := os.Getenv("TESSORA_RESERVATION_DIR")
	real, e := filepath.EvalSymlinks(dir)
	st, se := os.Stat(dir)
	if e != nil || se != nil || !st.IsDir() || !filepath.IsAbs(dir) || dir != real || st.Mode().Perm()&0077 != 0 {
		return nil, store.ErrDenied
	}
	dsn := os.Getenv("TESSORA_RESERVATION_DATABASE")
	if dsn == "" {
		return nil, store.ErrDenied
	}
	pool, e := pgxpool.New(ctx, dsn)
	if e != nil {
		return nil, e
	}
	defer pool.Close()
	p := store.Principal{Role: "effect-service", Tenant: os.Getenv("TESSORA_TENANT"), Namespace: os.Getenv("TESSORA_NAMESPACE")}
	if e = pool.QueryRow(ctx, "SELECT session_user::text").Scan(&p.Actor); e != nil {
		return nil, e
	}
	db := bpm.Install(store.Store{Pool: pool, ID: rand.Text, WorkflowRecovery: true, ReconciliationKey: os.Getenv("TESSORA_RECONCILIATION_KEY"),
		Effects: &store.EffectRuntime{Authorize: store.ApprovedEffect, Providers: map[string]effect.Provider{reservation.Version: reservation.Fixture{Directory: dir}}}})
	if e = db.CheckBinding(ctx, p, p.Actor); e != nil {
		return nil, e
	}
	switch args[0] {
	case "prepare":
		return db.PrepareEffects(ctx, p, args[1], steps)
	case "status":
		return db.EffectProgress(ctx, p, args[1])
	case "advance", "seal":
		if len(args) == 3 {
			rev, e := strconv.ParseInt(args[2], 10, 64)
			if e == nil && rev > 0 {
				if args[0] == "seal" {
					return db.SealEffect(ctx, p, args[1], rev)
				}
				return db.AdvanceEffects(ctx, p, args[1], rev)
			}
		}
	}
	return nil, store.ErrDenied
}
