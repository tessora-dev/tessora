package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

// Verify the exact pair retained after an election without consuming or
// acknowledging either result. Bind each payload to its original attempt.
func results(nc *nats.Conn, args []string) error {
	if len(args) != 5 {
		return errors.New("expected start and two attempt/digest pairs")
	}
	start, err := strconv.ParseUint(args[0], 10, 64)
	if err != nil || start == 0 || args[1] == args[3] {
		return errors.New("invalid result interval")
	}
	want := map[string]string{args[1]: args[2], args[3]: args[4]}
	js, err := jetstream.New(nc)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s, err := js.Stream(ctx, "RESULTS")
	if err != nil {
		return err
	}
	for i := range 2 {
		seq := start + uint64(i)
		m, err := s.GetMsg(ctx, seq)
		if err != nil {
			return err
		}
		id := m.Header.Get(jetstream.MsgIDHeader)
		if m.Sequence != seq || len(m.Header.Values(jetstream.MsgIDHeader)) != 1 || id == "" || want[id] != fmt.Sprintf("%x", sha256.Sum256(m.Data)) {
			return errors.New("missing, changed or duplicate late result")
		}
		if (id == args[1] && m.Subject != "evt.v1.acme.echo.result") || (id == args[3] && m.Subject != "evt.v1.acme.length.result") {
			return errors.New("result on wrong subject")
		}
		delete(want, id)
		fmt.Println("verified late result", seq, id)
	}
	return nil
}
