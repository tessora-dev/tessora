package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"

	"example.com/tessora/internal/store"
	"example.com/tessora/internal/transport"
	"github.com/gowebpki/jcs"
)

func mountTriggers(ctx context.Context, b transport.Broker, mux *http.ServeMux, path string) error {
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
	var defs []store.Trigger
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(&defs) != nil || dec.Decode(new(any)) != io.EOF {
		return errors.New("invalid trigger profile")
	}
	return b.MountTriggers(ctx, mux, defs, func(name string) ([]byte, error) { return os.ReadFile("/server/" + name) })
}
