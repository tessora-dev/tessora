package main

import (
	"github.com/nats-io/nats.go/jetstream"
	"slices"
	"testing"
	"time"
)

func records(ids ...string) []*jetstream.RawStreamMsg {
	var out []*jetstream.RawStreamMsg
	for i, id := range ids {
		m := marker(id)
		out = append(out, &jetstream.RawStreamMsg{Subject: m.Subject, Sequence: uint64(i + 1), Header: m.Header, Data: m.Data})
	}
	return out
}

func TestReconcile(t *testing.T) {
	ids := []string{"open", "a", "b", "cut"}
	for _, accepted := range [][]string{nil, {"a"}, {"b"}, {"a", "b"}} {
		msgs := records(append(append([]string{"open"}, accepted...), "cut")...)
		for range 2 {
			got, err := reconcile(msgs, ids)
			if err != nil || !slices.Equal(got, accepted) {
				t.Fatalf("%v: %v %v", accepted, got, err)
			}
		}
	}
	for _, invalid := range [][]string{{"open"}, {"a", "cut"}, {"open", "a"}, {"open", "x", "cut"}, {"open", "b", "a", "cut"}, {"open", "a", "a", "cut"}, {"open", "cut", "a"}} {
		if _, err := reconcile(records(invalid...), ids); err == nil {
			t.Fatalf("accepted %v", invalid)
		}
	}
	for _, alter := range []func(*jetstream.RawStreamMsg){
		func(m *jetstream.RawStreamMsg) { m.Sequence++ },
		func(m *jetstream.RawStreamMsg) { m.Subject = "cmd.v1.acme.echo.pure" },
		func(m *jetstream.RawStreamMsg) { m.Data = []byte("changed") },
		func(m *jetstream.RawStreamMsg) { m.Header.Add(jetstream.MsgIDHeader, "a") },
	} {
		msgs := records("open", "a", "cut")
		alter(msgs[1])
		if _, err := reconcile(msgs, ids); err == nil {
			t.Fatal("accepted corrupt evidence")
		}
	}
}

func TestCutReceipt(t *testing.T) {
	created := time.Unix(10, 0)
	ids := []string{"open", "one", "cut"}
	info := &jetstream.StreamInfo{Created: created, State: jetstream.StreamState{LastSeq: 3}}
	good := cutReceipt{created, ids, 3}
	if !good.matches(info, ids) {
		t.Fatal("lost valid acknowledgment")
	}
	for _, bad := range []cutReceipt{{}, {created.Add(time.Second), ids, 3}, {created, ids, 2}, {created, []string{"open", "other", "cut"}, 3}} {
		if bad.matches(info, ids) {
			t.Fatal("accepted unrelated acknowledgment")
		}
	}
}
