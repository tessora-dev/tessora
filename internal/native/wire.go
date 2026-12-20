// Package native implements the isolated 1.3 execution transport. It has no
// dependency on legacy subjects, application handlers or a database driver.
package native

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/gowebpki/jcs"
	"github.com/nats-io/nats.go"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

type Object = map[string]any

var Denied = errors.New("native: identity or contract mismatch")
var token = regexp.MustCompile("^[a-z][a-z0-9_-]{0,62}$")

type Binding struct{ Tenant, Namespace, Worker, Instance, Session, Manifest string }

func (b Binding) valid() bool {
	for _, v := range []string{b.Tenant, b.Namespace, b.Worker, b.Instance, b.Session} {
		if !token.MatchString(v) {
			return false
		}
	}
	return b.Session != "boot"
}
func (b Binding) Prefix() string { return "ts.v1." + b.Tenant + "." + b.Namespace }
func (b Binding) Runtime() string {
	return b.Prefix() + ".runtime." + b.Worker + "." + b.Instance + "." + b.Session
}
func (b Binding) Result() string {
	return b.Prefix() + ".result." + b.Worker + "." + b.Instance + "." + b.Session
}
func (b Binding) Match(p Object) bool {
	return b.valid() && p["tenant"] == b.Tenant && p["namespace"] == b.Namespace && p["worker"] == b.Worker && p["instance"] == b.Instance && p["session"] == b.Session
}
func Canonical(v any) ([]byte, error) {
	raw, e := json.Marshal(v)
	if e != nil {
		return nil, e
	}
	return jcs.Transform(raw)
}
func Digest(v any) string {
	c, e := Canonical(v)
	if e != nil {
		return ""
	}
	return fmt.Sprintf("sha256:%x", sha256.Sum256(c))
}

type Contracts map[string]*jsonschema.Schema

// Load consumes the authenticated frozen snapshot only.
func Load(files map[string][]byte) (Contracts, error) {
	m := Contracts{}
	for _, name := range []string{"renew-request", "runtime-rpc", "runtime-reply", "runtime-cancel", "runtime-desired", "signed-result", "signed-task-grant", "work", "local-invocation", "local-status", "adapter-call", "adapter-call-update"} {
		var doc Object
		if e := json.Unmarshal(files["contracts/"+name+".schema.json"], &doc); e != nil {
			return nil, e
		}
		c := jsonschema.NewCompiler()
		c.AssertFormat()
		if e := c.AddResource("urn:"+name, doc); e != nil {
			return nil, e
		}
		sc, e := c.Compile("urn:" + name)
		if e != nil {
			return nil, e
		}
		m[name] = sc
	}
	return m, nil
}
func (m Contracts) Decode(name string, raw []byte) (Object, error) {
	var o Object
	if len(raw) > 256<<10 || m[name] == nil || json.Unmarshal(raw, &o) != nil {
		return nil, Denied
	}
	c, e := Canonical(o)
	if e != nil || !bytes.Equal(raw, c) || m[name].Validate(o) != nil {
		return nil, Denied
	}
	return o, nil
}

type Public struct {
	ID  string
	Key ed25519.PublicKey
}
type Signer struct {
	ID  string
	Key ed25519.PrivateKey
}

func (s Signer) Public() Public { return Public{s.ID, s.Key.Public().(ed25519.PublicKey)} }

var enc = base64.RawURLEncoding

func header(id, typ string) string {
	h, _ := Canonical(Object{"alg": "EdDSA", "kid": id, "typ": typ})
	return enc.EncodeToString(h)
}
func (s Signer) Sign(typ string, p Object) ([]byte, error) {
	c, e := Canonical(p)
	if e != nil {
		return nil, e
	}
	h := header(s.ID, typ)
	sig := ed25519.Sign(s.Key, []byte(h+"."+enc.EncodeToString(c)))
	return Canonical(Object{"payload": p, "jws": h + ".." + enc.EncodeToString(sig)})
}
func (m Contracts) Verify(k Public, typ string, raw []byte) (Object, error) {
	name := typ
	if typ == "result" || typ == "task-grant" {
		name = "signed-" + typ
	}
	o, e := m.Decode(name, raw)
	if e != nil {
		return nil, e
	}
	p, ok := o["payload"].(Object)
	j, _ := o["jws"].(string)
	h, s, found := strings.Cut(j, "..")
	if !ok || !found || h != header(k.ID, typ) || len(k.Key) != ed25519.PublicKeySize {
		return nil, Denied
	}
	sig, e := enc.Strict().DecodeString(s)
	c, _ := Canonical(p)
	if e != nil || !ed25519.Verify(k.Key, []byte(h+"."+enc.EncodeToString(c)), sig) {
		return nil, Denied
	}
	return p, nil
}
func Fresh(p Object, now time.Time) bool {
	a, _ := p["issuedAt"].(string)
	z, _ := p["expires"].(string)
	start, e := time.Parse(time.RFC3339Nano, a)
	end, f := time.Parse(time.RFC3339Nano, z)
	return e == nil && f == nil && end.After(start) && end.Sub(start) <= 15*time.Second && !start.After(now.Add(2*time.Second)) && now.Before(end)
}
func Stable(p Object) Object {
	q := Object{}
	for k, v := range p {
		if k != "issuedAt" && k != "expires" && k != "traceparent" {
			q[k] = v
		}
	}
	return q
}
func (b Binding) Route(p Object) (string, string, error) {
	id, _ := p["requestId"].(string)
	op, _ := p["operation"].(string)
	if !b.Match(p) || p["manifest"] != b.Manifest || !token.MatchString(id) {
		return "", "", Denied
	}
	path, _ := p["path"].(Object)
	body, _ := p["body"].(Object)
	task, _ := path["task"].(string)
	switch op {
	case "sync", "cancel_ack":
		if len(path) != 0 || p["grant"] != nil || op == "sync" && len(body) != 0 || op == "cancel_ack" && !b.Match(body) {
			return "", "", Denied
		}
	case "claim":
		if len(path) != 1 || !token.MatchString(task) || p["grant"] != nil || len(body) != 3 || body["session"] != b.Session || body["dispatch"] == nil || body["capability"] == nil {
			return "", "", Denied
		}
	case "renew", "call_read", "call_update":
		if len(path) != 1 || !token.MatchString(task) || p["grant"] == nil || op == "call_read" && len(body) != 0 || op == "call_update" && body["task"] != task {
			return "", "", Denied
		}
	default:
		return "", "", Denied
	}
	return b.Runtime() + ".rpc." + op, b.Runtime() + ".reply." + id, nil
}

// Call never falls back to a shared inbox or an HTTP credential.
func (m Contracts) Call(ctx context.Context, nc *nats.Conn, b Binding, s Signer, service, grant Public, p Object) (Object, error) {
	subject, reply, e := b.Route(p)
	if e != nil {
		return nil, e
	}
	data, e := s.Sign("runtime-rpc", p)
	if e != nil {
		return nil, e
	}
	if _, e = m.Decode("runtime-rpc", data); e != nil {
		return nil, e
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	sub, e := nc.SubscribeSync(reply)
	if e != nil {
		return nil, e
	}
	defer sub.Unsubscribe()
	if e = nc.PublishRequest(subject, reply, data); e != nil {
		return nil, e
	}
	msg, e := sub.NextMsgWithContext(ctx)
	if e != nil {
		return nil, e
	}
	out, e := m.Verify(service, "runtime-reply", msg.Data)
	if e != nil || out["requestId"] != p["requestId"] || out["requestDigest"] != Digest(p) || out["status"] != float64(200) {
		return nil, Denied
	}
	result := out["body"].(Object)
	switch p["operation"] {
	case "sync":
		e = m["runtime-desired"].Validate(result)
		if result["worker"] != b.Worker || result["tenant"] != b.Tenant || result["namespace"] != b.Namespace || result["manifest"] != b.Manifest {
			return nil, Denied
		}
	case "cancel_ack":
		if len(result) != 0 {
			e = Denied
		}
	case "renew":
		until, _ := result["leaseUntil"].(string)
		if _, err := time.Parse(time.RFC3339Nano, until); err != nil || result["epoch"] != float64(1) || len(result) != 2 {
			return nil, Denied
		}
	case "call_read", "call_update":
		e = m["adapter-call"].Validate(result)
		if result["task"] != p["path"].(Object)["task"] {
			return nil, Denied
		}
	case "claim":
		raw, _ := Canonical(result["grant"])
		g, err := m.Verify(grant, "task-grant", raw)
		until, _ := result["leaseUntil"].(string)
		lease, le := time.Parse(time.RFC3339Nano, until)
		deadline, _ := result["deadline"].(string)
		end, de := time.Parse(time.RFC3339Nano, deadline)
		_, hasInput := result["inputs"].(Object)
		if le != nil || de != nil || lease.After(end) || !hasInput || len(result) != 6 || err != nil || !b.Match(g) || g["task"] != p["path"].(Object)["task"] || g["dispatch"] != p["body"].(Object)["dispatch"] || g["capability"] != p["body"].(Object)["capability"] || g["epoch"] != result["epoch"] || g["expires"] != result["deadline"] {
			e = Denied
		}
	}
	if e != nil {
		return nil, e
	}
	return result, nil
}
