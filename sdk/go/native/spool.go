package native

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"

	wire "example.com/tessora/internal/native"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

// Spool binds one private directory to a single Runtime process identity.
// Preserve the first signed bytes through the entire redelivery window.
type Spool struct {
	Dir       string
	Binding   wire.Binding
	Contracts wire.Contracts
	Key       wire.Public
	Channel   wire.Channel
}

func (s Spool) Publish(ctx context.Context, js jetstream.JetStream, work *nats.Msg, raw []byte) error {
	p, e := s.Contracts.Verify(s.Key, "result", raw)
	if e != nil || !s.Binding.Match(p) {
		return wire.Denied
	}
	w, e := s.Contracts.Decode("work", work.Data)
	if e != nil || w["tenant"] != p["tenant"] || w["namespace"] != p["namespace"] || w["task"] != p["task"] || w["dispatch"] != p["dispatch"] || w["capability"] != p["capability"] || w["traceparent"] != p["traceparent"] {
		return wire.Denied
	}
	info, e := os.Lstat(s.Dir)
	if e != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return wire.Denied
	}
	id := p["messageId"].(string)
	path := filepath.Join(s.Dir, id)
	f, e := os.CreateTemp(s.Dir, ".pending-")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	if _, e = f.Write(raw); e == nil {
		e = f.Sync()
	}
	closeErr := f.Close()
	if e != nil {
		return e
	}
	if closeErr != nil {
		return closeErr
	}
	if e = os.Link(f.Name(), path); e != nil && !errors.Is(e, os.ErrExist) {
		return e
	}
	d, e := os.Open(s.Dir)
	if e != nil {
		return e
	}
	defer d.Close()
	if e = d.Sync(); e != nil {
		return e
	}
	saved, e := os.ReadFile(path)
	if e != nil || !bytes.Equal(raw, saved) {
		return wire.Denied
	}
	if e = s.Channel.Publish(ctx, js, s.Binding.Result(), id, saved); e != nil {
		return e
	}
	return work.Respond([]byte("+ACK"))
}

// Success signs a pure handler's output commitment for an admitted call.
// This shadow profile uses the invocation as its deterministic output ref.
func (s Spool) Success(signer wire.Signer, work, claim, invocation, status Object, id string) ([]byte, error) {
	b := s.Binding
	if status["state"] != "SUCCEEDED" || status["invocation"] != invocation["invocation"] || status["epoch"] != claim["epoch"] || invocation["epoch"] != claim["epoch"] || work["tenant"] != b.Tenant || work["namespace"] != b.Namespace || work["traceparent"] != invocation["traceparent"] || claim["deadline"] != invocation["deadline"] || wire.Digest(claim["inputs"]) != wire.Digest(invocation["input"]) {
		return nil, wire.Denied
	}
	p := Object{
		"tenant": b.Tenant, "namespace": b.Namespace, "worker": b.Worker, "instance": b.Instance, "session": b.Session,
		"task": work["task"], "dispatch": work["dispatch"], "epoch": claim["epoch"], "messageId": id,
		"capability": work["capability"], "traceparent": work["traceparent"], "expires": claim["deadline"],
		"usage": Object{"tokens": 0, "microUSD": 0}, "outcome": "SUCCEEDED", "outputRef": invocation["invocation"],
		"outputDigest": wire.Digest(status["output"]),
	}
	raw, e := signer.Sign("result", p)
	if e != nil {
		return nil, e
	}
	if _, e = s.Contracts.Verify(s.Key, "result", raw); e != nil {
		return nil, e
	}
	return raw, nil
}
