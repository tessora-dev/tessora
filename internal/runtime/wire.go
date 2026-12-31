// Package runtime is the wire of the worker Runtime protocol, version 1 of
// the wf/v1 line: subjects, the request and reply envelopes, and the client
// call. design/runtime-contract.md is its contract. The package has no
// database driver. The Controller's side is in internal/transport.
package runtime

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/gowebpki/jcs"
	"github.com/nats-io/nats.go"
)

const (
	Protocol = 1
	// MaxMessage bounds a request and a reply, except the reply to input.
	MaxMessage = 64 << 10
	// InputPiece is the most bytes of an object in one reply to input, and
	// MaxInput the largest object.
	InputPiece = 256 << 10
	MaxInput   = 1 << 20
	// Window is the longest validity a request may claim.
	Window = 15 * time.Second
	// Skew is the clock difference the Controller allows.
	Skew = 2 * time.Second
	// Wait is how long a Runtime waits for one reply.
	Wait = 2 * time.Second
)

var (
	scope     = regexp.MustCompile("^[a-z0-9][a-z0-9_-]{0,95}$")
	worker    = regexp.MustCompile("^[a-z][a-z0-9_-]{0,95}$")
	instance  = regexp.MustCompile("^[a-z0-9][a-z0-9_-]{0,62}$")
	word      = regexp.MustCompile("^[a-z][a-z0-9]{0,62}$")
	operation = regexp.MustCompile("^[a-z][a-z_]{0,31}$")
)

// Address names one Runtime process. Session is empty before registration.
type Address struct{ Tenant, Namespace, Worker, Instance, Session string }

func (a Address) Valid() bool {
	return scope.MatchString(a.Tenant) && scope.MatchString(a.Namespace) && worker.MatchString(a.Worker) &&
		instance.MatchString(a.Instance) && (a.Session == "" || word.MatchString(a.Session) && a.Session != "boot")
}

func (a Address) root() string {
	session := a.Session
	if session == "" {
		session = "boot"
	}
	return "ts.v1." + a.Tenant + "." + a.Namespace + ".runtime." + a.Worker + "." + a.Instance + "." + session
}

// RPC is the subject of one operation.
func (a Address) RPC(op string) string { return a.root() + ".rpc." + op }

// Reply is the only subject on which the Controller answers a request.
func (a Address) Reply(requestID string) string { return a.root() + ".reply." + requestID }

// Requests matches every request of one namespace.
func Requests(tenant, namespace string) string {
	return "ts.v1." + tenant + "." + namespace + ".runtime.*.*.*.rpc.*"
}

// Hint is the subject that tells every Runtime of a pool to sync.
func Hint(tenant, namespace, pool string) string {
	return "ts.v1." + tenant + "." + namespace + ".runtime." + pool + ".desired"
}

// Parse reads the address and the operation from a request subject.
func Parse(subject string) (Address, string, bool) {
	t := strings.Split(subject, ".")
	if len(t) != 10 || t[0] != "ts" || t[1] != "v1" || t[4] != "runtime" || t[8] != "rpc" || !operation.MatchString(t[9]) {
		return Address{}, "", false
	}
	a := Address{Tenant: t[2], Namespace: t[3], Worker: t[5], Instance: t[6], Session: t[7]}
	if a.Session == "boot" {
		a.Session = ""
	}
	return a, t[9], a.Valid()
}

// Request is the envelope of every operation. It is not signed. The broker
// identity and its subject permissions authenticate the sender.
type Request struct {
	Protocol    int               `json:"protocol"`
	RequestID   string            `json:"requestId"`
	Tenant      string            `json:"tenant"`
	Namespace   string            `json:"namespace"`
	Worker      string            `json:"worker"`
	Instance    string            `json:"instance"`
	Session     *string           `json:"session"`
	Operation   string            `json:"operation"`
	IssuedAt    time.Time         `json:"issuedAt"`
	Expires     time.Time         `json:"expires"`
	Traceparent string            `json:"traceparent,omitempty"`
	Path        map[string]string `json:"path"`
	Body        json.RawMessage   `json:"body"`
}

type Reply struct {
	RequestID     string          `json:"requestId"`
	RequestDigest string          `json:"requestDigest"`
	Status        int             `json:"status"`
	Body          json.RawMessage `json:"body"`
	ServerTime    time.Time       `json:"serverTime"`
}

// Error is an answer other than 200.
type Error struct {
	Status  int    `json:"-"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return e.Code }

// Code returns the code of a refused request, or the empty string.
func Code(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

var (
	// ErrNoReply means that the outcome is unknown. The caller repeats the
	// request with the same ID.
	ErrNoReply = errors.New("runtime: no reply")
	// ErrReply means that an answer arrived that this request did not cause.
	ErrReply = errors.New("runtime: reply does not match the request")
)

// Digest is the reply's proof of which request it answers.
func Digest(request []byte) (string, error) {
	c, err := jcs.Transform(request)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("sha256:%x", sha256.Sum256(c)), nil
}

// Decode checks a received request against its subject and the clock. It
// returns the address even when it refuses, so that the refusal can be sent
// to the sender's reply subject.
func Decode(subject string, data []byte, now time.Time) (Request, Address, *Error) {
	var r Request
	a, op, ok := Parse(subject)
	if !ok {
		return r, a, &Error{Status: 403, Code: "ACCESS_DENIED"}
	}
	bad := &Error{Status: 422, Code: "INVALID_SCHEMA"}
	if len(data) > MaxMessage {
		return r, a, bad
	}
	// A malformed request is answered when its ID can still be read.
	var id struct {
		RequestID string `json:"requestId"`
	}
	if json.Unmarshal(data, &id) != nil || !word.MatchString(id.RequestID) {
		return r, a, bad
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if d.Decode(&r) != nil || d.More() {
		r = Request{RequestID: id.RequestID}
		return r, a, bad
	}
	var body map[string]json.RawMessage
	if r.Protocol != Protocol || r.Path == nil || json.Unmarshal(r.Body, &body) != nil || body == nil {
		return r, a, bad
	}
	session := ""
	if r.Session != nil {
		session = *r.Session
	}
	// The subject carries the identity that the broker checked. A body that
	// names another one is refused, never corrected.
	if r.Tenant != a.Tenant || r.Namespace != a.Namespace || r.Worker != a.Worker || r.Instance != a.Instance ||
		session != a.Session || r.Session != nil && session == "" || r.Operation != op {
		return r, a, &Error{Status: 403, Code: "ACCESS_DENIED"}
	}
	life := r.Expires.Sub(r.IssuedAt)
	if r.IssuedAt.IsZero() || life <= 0 || life > Window {
		return r, a, bad
	}
	if now.Add(Skew).Before(r.IssuedAt) {
		return r, a, &Error{Status: 408, Code: "REQUEST_NOT_YET_VALID"}
	}
	if !now.Add(-Skew).Before(r.Expires) {
		return r, a, &Error{Status: 408, Code: "REQUEST_EXPIRED"}
	}
	return r, a, nil
}

// Answer builds the reply to one request.
func Answer(request []byte, requestID string, now time.Time, body any, refusal *Error) ([]byte, error) {
	out := Reply{RequestID: requestID, Status: 200, ServerTime: now.UTC()}
	var err error
	// A request that is not JSON has no canonical form and no digest.
	out.RequestDigest, _ = Digest(request)
	if refusal != nil {
		out.Status, body = refusal.Status, refusal
	}
	if out.Body, err = json.Marshal(body); err != nil {
		return nil, err
	}
	return json.Marshal(out)
}

// Client sends requests for one Runtime process.
type Client struct {
	NC      *nats.Conn
	Address Address
	Now     func() time.Time
}

// Call sends one request and waits once for its reply. A refusal is an
// *Error. ErrNoReply leaves the outcome unknown.
func (c Client) Call(ctx context.Context, op, requestID string, path map[string]string, body, out any) error {
	if !c.Address.Valid() || !operation.MatchString(op) || !word.MatchString(requestID) {
		return &Error{Status: 422, Code: "INVALID_SCHEMA"}
	}
	now := time.Now
	if c.Now != nil {
		now = c.Now
	}
	if path == nil {
		path = map[string]string{}
	}
	if body == nil {
		body = struct{}{}
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	a, at := c.Address, now().UTC()
	r := Request{Protocol: Protocol, RequestID: requestID, Tenant: a.Tenant, Namespace: a.Namespace, Worker: a.Worker, Instance: a.Instance,
		Operation: op, IssuedAt: at, Expires: at.Add(Window), Path: path, Body: raw}
	if a.Session != "" {
		r.Session = &a.Session
	}
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if len(data) > MaxMessage {
		return &Error{Status: 422, Code: "INVALID_SCHEMA"}
	}
	want, err := Digest(data)
	if err != nil {
		return err
	}
	sub, err := c.NC.SubscribeSync(a.Reply(requestID))
	if err != nil {
		return err
	}
	defer sub.Unsubscribe()
	if err = c.NC.Publish(a.RPC(op), data); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, Wait)
	defer cancel()
	for {
		msg, err := sub.NextMsgWithContext(ctx)
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, nats.ErrTimeout) {
				return ErrNoReply
			}
			return err
		}
		var reply Reply
		if json.Unmarshal(msg.Data, &reply) != nil || reply.RequestID != requestID {
			return ErrReply
		}
		if reply.RequestDigest != want {
			// The answer to an earlier send of this request ID. Each send has
			// its own issuedAt, so only the answer to this send is accepted.
			continue
		}
		if reply.Status != 200 {
			e := &Error{Status: reply.Status}
			if json.Unmarshal(reply.Body, e) != nil || e.Code == "" {
				return ErrReply
			}
			return e
		}
		if out == nil {
			return nil
		}
		return json.Unmarshal(reply.Body, out)
	}
}

// InstanceName makes an instance token of a host name. A pod name is one
// already.
func InstanceName(host string) string {
	var b strings.Builder
	for _, c := range strings.ToLower(host) {
		switch {
		case b.Len() == 63:
		case c >= 'a' && c <= 'z' || c >= '0' && c <= '9':
			b.WriteRune(c)
		case b.Len() > 0:
			b.WriteByte('-')
		}
	}
	return b.String()
}
