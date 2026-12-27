// Command checkpoint runs with a dedicated, scope-bound recovery login.
// A transport failure must never cause the operator to print a DSN.
package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/gowebpki/jcs"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"example.com/tessora/internal/blob"
	"example.com/tessora/internal/domainpack"
	"example.com/tessora/internal/store"
	"example.com/tessora/internal/transport"
)

func main() {
	args := os.Args
	if (len(args) != 5 || args[1] != "seal") && (len(args) != 6 || args[1] != "resume" || len(args[5]) != 64) {
		fmt.Fprintln(os.Stderr, "usage: checkpoint seal tenant ns epoch | checkpoint resume tenant ns epoch sha256")
		os.Exit(2)
	}
	if e := run(args); e == store.ErrAlreadyActive {
		fmt.Fprintln(os.Stderr, "already activated on this target")
		fmt.Println(args[5])
		return
	} else if e != nil {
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
	if path := os.Getenv("TESSORA_CHECKPOINT_PACK"); path != "" {
		db.PackCatalog, e = domainpack.OpenBundle(path, os.Getenv("TESSORA_CHECKPOINT_PACK_SHA256"))
		if e != nil {
			return e
		}
		db.Pack, e = db.PackCatalog.Load(os.Getenv("TESSORA_CHECKPOINT_EDITION"))
		if e != nil || db.Pack == nil {
			return store.ErrDenied
		}
	}
	if addr := os.Getenv("TESSORA_CHECKPOINT_S3"); addr != "" {
		db.Objects, e = blob.Existing(addr, os.Getenv("TESSORA_CHECKPOINT_ACCESS"), os.Getenv("TESSORA_CHECKPOINT_SECRET"), true)
		if e != nil {
			return e
		}
	}
	var capture store.Capture
	if path := os.Getenv("TESSORA_CHECKPOINT_INVENTORY"); path != "" {
		if expected != "" {
			return store.ErrDenied
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		raw, err := io.ReadAll(io.LimitReader(f, 4<<20+1))
		if err != nil || len(raw) > 4<<20 {
			return store.ErrLimit
		}
		if _, err = jcs.Transform(raw); err != nil {
			return err
		}
		var cuts []store.EventCut
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if dec.Decode(&cuts) != nil || dec.Decode(new(any)) != io.EOF || len(cuts) == 0 {
			return store.ErrEvidence
		}
		var js jetstream.JetStream
		for _, cut := range cuts {
			if cut.Rule.Kind != "jetstream" {
				continue
			}
			url := os.Getenv("TESSORA_CHECKPOINT_NATS")
			if url == "" {
				return store.ErrDenied
			}
			nc, err := nats.Connect(url, nats.NoReconnect(), nats.Timeout(5*time.Second))
			if err != nil {
				return err
			}
			defer nc.Close()
			js, err = jetstream.New(nc)
			if err != nil {
				return err
			}
			break
		}
		capture = transport.RecoveryCapture(cuts, js, func(name string) ([]byte, error) {
			dir := os.Getenv("TESSORA_CHECKPOINT_KEYS")
			if !filepath.IsAbs(dir) || filepath.Base(name) != name {
				return nil, store.ErrDenied
			}
			return os.ReadFile(filepath.Join(dir, name))
		})
	}
	digest, e := db.PlannedCheckpoint(ctx, p, args[4], expected, capture)
	if e != nil {
		return e
	}
	_, e = fmt.Println(digest)
	return e
}
