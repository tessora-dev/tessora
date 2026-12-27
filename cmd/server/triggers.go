package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"sync"

	"example.com/tessora/internal/store"
	"example.com/tessora/internal/transport"
	"github.com/gowebpki/jcs"
)

func mountTriggers(ctx context.Context, b transport.Broker, mux *http.ServeMux, path string) error {
	return loadTriggers(ctx, b, mux, path, func(name string) ([]byte, error) { return os.ReadFile("/server/" + name) })
}

type tenantIngress struct{ lanes sync.Map }

func (t *tenantIngress) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("tenant")
	lane, ok := t.lanes.Load(name)
	if !ok {
		w.WriteHeader(404)
		return
	}
	http.StripPrefix("/tenants/"+name, lane.(http.Handler)).ServeHTTP(w, r)
}

func loadTriggers(ctx context.Context, b transport.Broker, mux *http.ServeMux, path string, read func(string) ([]byte, error)) error {
	if path == "" {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, (1<<20)+1))
	if err != nil || len(raw) > 1<<20 {
		return errors.New("invalid trigger profile")
	}
	// Reject duplicate properties before decoding the typed operator profile.
	if _, err := jcs.Transform(raw); err != nil {
		return errors.New("ambiguous trigger profile")
	}
	if bytes.HasPrefix(bytes.TrimSpace(raw), []byte("{")) {
		var cfg struct {
			Replica string
			Fleets  []store.Fleet
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if dec.Decode(&cfg) != nil || dec.Decode(new(any)) != io.EOF {
			return errors.New("invalid trigger fleet")
		}
		return b.MountFleets(ctx, mux, cfg.Replica, cfg.Fleets, read)
	}
	var defs []store.Trigger
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(&defs) != nil || dec.Decode(new(any)) != io.EOF {
		return errors.New("invalid trigger profile")
	}
	return b.MountTriggers(ctx, mux, defs, read)
}
