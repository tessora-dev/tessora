package runtime

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestSubjects(t *testing.T) {
	a := Address{Tenant: "acme", Namespace: "lab", Worker: "echo", Instance: "pod-a"}
	if a.RPC("register") != "ts.v1.acme.lab.runtime.echo.pod-a.boot.rpc.register" || a.Reply("r1") != "ts.v1.acme.lab.runtime.echo.pod-a.boot.reply.r1" {
		t.Fatal(a.RPC("register"), a.Reply("r1"))
	}
	a.Session = "s1"
	if a.RPC("claim") != "ts.v1.acme.lab.runtime.echo.pod-a.s1.rpc.claim" || Requests("acme", "lab") != "ts.v1.acme.lab.runtime.*.*.*.rpc.*" ||
		Hint("acme", "lab", "echo") != "ts.v1.acme.lab.runtime.echo.desired" {
		t.Fatal(a.RPC("claim"))
	}
	got, op, ok := Parse(a.RPC("claim"))
	if !ok || got != a || op != "claim" {
		t.Fatal(got, op, ok)
	}
	got, op, ok = Parse("ts.v1.acme.lab.runtime.echo.pod-a.boot.rpc.register")
	if !ok || got.Session != "" || op != "register" {
		t.Fatal(got, op, ok)
	}
	for _, subject := range []string{
		"ts.v1.acme.lab.runtime.echo.pod-a.s1.reply.claim", "ts.v2.acme.lab.runtime.echo.pod-a.s1.rpc.claim",
		"ts.v1.acme.lab.runtime.echo.pod-a.s1.rpc.claim.more", "ts.v1.acme.lab.runtime.echo.pod-a.s1.rpc",
		"ts.v1.ACME.lab.runtime.echo.pod-a.s1.rpc.claim", "ts.v1.acme.lab.runtime.Echo.pod-a.s1.rpc.claim",
		"ts.v1.acme.lab.runtime.echo.pod-a.1s.rpc.claim", "ts.v1.acme.lab.runtime.echo.pod-a.s1.rpc.Claim",
		"ts.v1.acme.lab.runtime.echo.*.s1.rpc.claim", "ts.v1.acme.lab.runtime.echo.>", "ts.v1.acme.lab.work.echo.pod-a.s1.rpc.claim",
	} {
		if _, _, ok := Parse(subject); ok {
			t.Fatal("parsed ", subject)
		}
	}
	// A session can never be named boot, which is the registration subject.
	if (Address{Tenant: "acme", Namespace: "lab", Worker: "echo", Instance: "pod-a", Session: "boot"}).Valid() {
		t.Fatal("session named boot")
	}
	// A pool of a Domain Pack and a random lab tenant fit the tokens.
	if !(Address{Tenant: "3x7kq2", Namespace: "lab", Worker: "dp_" + strings.Repeat("0", 64), Instance: "worker-7d9f-abcde"}).Valid() {
		t.Fatal("pack pool refused")
	}
}

func TestDecode(t *testing.T) {
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	a := Address{Tenant: "acme", Namespace: "lab", Worker: "echo", Instance: "pod-a", Session: "s1"}
	request := func(change func(map[string]any)) []byte {
		r := map[string]any{"protocol": 1, "requestId": "r1", "tenant": "acme", "namespace": "lab", "worker": "echo", "instance": "pod-a", "session": "s1",
			"operation": "sync", "issuedAt": now, "expires": now.Add(Window), "path": map[string]any{}, "body": map[string]any{}}
		if change != nil {
			change(r)
		}
		raw, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	r, got, refusal := Decode(a.RPC("sync"), request(nil), now)
	if refusal != nil || got != a || r.RequestID != "r1" || r.Operation != "sync" {
		t.Fatal(refusal, got, r)
	}
	for name, tc := range map[string]struct {
		change func(map[string]any)
		at     time.Time
		status int
		code   string
	}{
		"tenant":        {func(r map[string]any) { r["tenant"] = "other" }, now, 403, "ACCESS_DENIED"},
		"worker":        {func(r map[string]any) { r["worker"] = "length" }, now, 403, "ACCESS_DENIED"},
		"instance":      {func(r map[string]any) { r["instance"] = "pod-b" }, now, 403, "ACCESS_DENIED"},
		"session":       {func(r map[string]any) { r["session"] = "s2" }, now, 403, "ACCESS_DENIED"},
		"null session":  {func(r map[string]any) { r["session"] = nil }, now, 403, "ACCESS_DENIED"},
		"empty session": {func(r map[string]any) { r["session"] = "" }, now, 403, "ACCESS_DENIED"},
		"operation":     {func(r map[string]any) { r["operation"] = "claim" }, now, 403, "ACCESS_DENIED"},
		"unknown":       {func(r map[string]any) { r["grant"] = "x" }, now, 422, "INVALID_SCHEMA"},
		"protocol":      {func(r map[string]any) { r["protocol"] = 2 }, now, 422, "INVALID_SCHEMA"},
		"path":          {func(r map[string]any) { r["path"] = nil }, now, 422, "INVALID_SCHEMA"},
		"body":          {func(r map[string]any) { r["body"] = "text" }, now, 422, "INVALID_SCHEMA"},
		"null body":     {func(r map[string]any) { r["body"] = nil }, now, 422, "INVALID_SCHEMA"},
		"long":          {func(r map[string]any) { r["expires"] = now.Add(Window + time.Second) }, now, 422, "INVALID_SCHEMA"},
		"no life":       {func(r map[string]any) { r["expires"] = now }, now, 422, "INVALID_SCHEMA"},
		"expired":       {nil, now.Add(Window + Skew), 408, "REQUEST_EXPIRED"},
		"early":         {nil, now.Add(-Skew - time.Second), 408, "REQUEST_NOT_YET_VALID"},
	} {
		r, got, refusal := Decode(a.RPC("sync"), request(tc.change), tc.at)
		if refusal == nil || refusal.Status != tc.status || refusal.Code != tc.code || got != a || r.RequestID != "r1" {
			t.Fatal(name, ": ", refusal, got, r.RequestID)
		}
	}
	// The clock allowance holds up to its edge.
	for _, at := range []time.Time{now.Add(-Skew), now.Add(Window + Skew - time.Millisecond)} {
		if _, _, refusal := Decode(a.RPC("sync"), request(nil), at); refusal != nil {
			t.Fatal(at, refusal)
		}
	}
	// A request whose ID cannot be read gets no answer, because the reply
	// subject is computed from it.
	// Neither does one over the size limit, which is not read at all.
	for _, raw := range [][]byte{[]byte("{"), request(func(r map[string]any) { r["body"] = map[string]any{"x": strings.Repeat("x", MaxMessage)} }), request(func(r map[string]any) { r["requestId"] = "R 1" }), request(func(r map[string]any) { r["requestId"] = "a.b" }), request(func(r map[string]any) { r["requestId"] = ">" })} {
		if r, _, refusal := Decode(a.RPC("sync"), raw, now); refusal == nil || r.RequestID != "" {
			t.Fatal("request ID accepted: ", string(raw))
		}
	}
	if _, got, refusal := Decode("ts.v1.acme.lab.runtime.echo.pod-a.s1.reply.r1", request(nil), now); refusal == nil || got.Valid() {
		t.Fatal("decoded a request from a reply subject")
	}
	// Registration has no session yet.
	boot := a
	boot.Session = ""
	if _, _, refusal := Decode(boot.RPC("register"), request(func(r map[string]any) { r["session"], r["operation"] = nil, "register" }), now); refusal != nil {
		t.Fatal(refusal)
	}
	if _, _, refusal := Decode(boot.RPC("register"), request(func(r map[string]any) { r["session"], r["operation"] = "boot", "register" }), now); refusal == nil {
		t.Fatal("session named boot")
	}
}

func TestAnswer(t *testing.T) {
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	// The digest is over the canonical form, so it does not depend on the
	// order or spacing of the sender's JSON.
	one, err := Digest([]byte(`{"b":1,"a":{"d":2,"c":"x"}}`))
	two, _ := Digest([]byte("{ \"a\": {\"c\":\"x\",\"d\":2},\n \"b\":1 }"))
	other, _ := Digest([]byte(`{"b":2,"a":{"d":2,"c":"x"}}`))
	if err != nil || one != two || one == other || len(one) != len("sha256:")+64 {
		t.Fatal(one, two, other, err)
	}
	request := []byte(`{"requestId":"r1"}`)
	raw, err := Answer(request, "r1", now, map[string]any{"ok": true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var reply Reply
	want, _ := Digest(request)
	if json.Unmarshal(raw, &reply) != nil || reply.RequestID != "r1" || reply.RequestDigest != want || reply.Status != 200 || string(reply.Body) != `{"ok":true}` || !reply.ServerTime.Equal(now) {
		t.Fatal(string(raw))
	}
	raw, err = Answer(request, "r1", now, map[string]any{"secret": true}, &Error{Status: 409, Code: "STALE_LEASE", Message: "Conflict"})
	if err != nil || json.Unmarshal(raw, &reply) != nil || reply.Status != 409 || string(reply.Body) != `{"code":"STALE_LEASE","message":"Conflict"}` {
		t.Fatal(string(raw))
	}
	if Code(&Error{Code: "STALE_LEASE"}) != "STALE_LEASE" || Code(ErrNoReply) != "" {
		t.Fatal("code")
	}
}

func TestInstanceName(t *testing.T) {
	for host, want := range map[string]string{
		"length-7d9f-abcde": "length-7d9f-abcde", "Worker_1.example.COM": "worker-1-example-com", "-x": "x", "": "",
		strings.Repeat("a", 80): strings.Repeat("a", 63),
	} {
		if got := InstanceName(host); got != want {
			t.Fatal(host, got)
		}
	}
}
