// Package trigger lets external sources emit workflow inputs without host access.
package trigger

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"example.com/tessora/internal/canonical"
)

const MaxBytes = 64 << 10
const Timestamp = "Tessora-Time"
const Signature = "Tessora-Signature"

var ErrEvent = errors.New("invalid trigger event")
var token = regexp.MustCompile("^[a-z0-9_-]{1,64}$")
var namespace = regexp.MustCompile("^[a-zA-Z0-9_-]{1,64}$")
var delivery = regexp.MustCompile("^[a-zA-Z0-9._:-]{1,128}$")

type Address struct{ Tenant, Namespace, ID, Kind string }

// Versioned binds the revision to the signature, preserving path and subject.
func (a Address) Versioned(version int) Address {
	if version > 0 {
		a.Kind += "@" + strconv.Itoa(version)
	}
	return a
}

func (a Address) Valid() bool {
	return token.MatchString(a.Tenant) && namespace.MatchString(a.Namespace) && token.MatchString(a.ID)
}
func (a Address) Subject() string { return "trigger.v1." + a.Tenant + "." + a.Namespace + "." + a.ID }
func (a Address) Path() string    { return "/triggers/v1/" + a.ID }

type Event struct {
	ID    string         `json:"id"`
	Input map[string]any `json:"input"`
}

// CutReceipt records an event identity and the same canonical digest used
// by the workflow ledger. Journal it at the stream sequence from PubAck.
type CutReceipt struct{ ID, Digest string }

func (e Event) Receipt() (CutReceipt, error) {
	if !e.Valid() {
		return CutReceipt{}, ErrEvent
	}
	digest, err := canonical.Digest(e)
	if err != nil {
		return CutReceipt{}, err
	}
	return CutReceipt{ID: e.ID, Digest: digest}, nil
}

func (e Event) Valid() bool {
	b, err := json.Marshal(e)
	return err == nil && len(b) <= MaxBytes && delivery.MatchString(e.ID) && e.Input != nil && Portable(e.Input)
}

// CaseRef binds a delivery to an intended owner and case without granting
// access. The current owner must separately authorize the full event.
func (a Address) CaseRef(owner, caseID string) string {
	data, _ := json.Marshal([]string{"case-ref/v1", a.Tenant, a.Namespace, a.ID, owner, caseID})
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

// Source adapters retain the event and its stable ID until emit succeeds.
type Source interface {
	Run(ctx context.Context, emit func(context.Context, Event) error) error
}

func (a Address) mac(key []byte, stamp string, body []byte) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(a.Subject() + "\n" + a.Kind + "\n" + stamp + "\n"))
	h.Write(body)
	return h.Sum(nil)
}

// Encode builds a signed HTTP body or JetStream message. Copy both headers.
func (a Address) Encode(e Event, key []byte, now time.Time) ([]byte, http.Header, error) {
	body, err := json.Marshal(e)
	if err != nil || !a.Valid() || len(key) != 32 || !delivery.MatchString(e.ID) || e.Input == nil || len(body) > MaxBytes {
		return nil, nil, ErrEvent
	}
	stamp := strconv.FormatInt(now.Unix(), 10)
	h := http.Header{}
	h.Set(Timestamp, stamp)
	h.Set(Signature, hex.EncodeToString(a.mac(key, stamp, body)))
	if _, err := a.Decode(body, h, key, now); err != nil {
		return nil, nil, ErrEvent
	}
	return body, h, nil
}

// Portable checks that JSON can be represented by the host's jsonb store.
// Strip escaped backslashes before looking for a zero code point.
func Portable(input map[string]any) bool {
	b, err := json.Marshal(input)
	return err == nil && len(b) <= MaxBytes && !bytes.Contains(bytes.ReplaceAll(b, []byte("\\\\"), nil), []byte("\\u0000"))
}

// Decode uses broker storage time for queued deliveries and host time for HTTP.
func (a Address) Decode(body []byte, h http.Header, key []byte, at time.Time) (Event, error) {
	var e Event
	stamp := h.Get(Timestamp)
	sec, err := strconv.ParseInt(stamp, 10, 64)
	tag, bad := hex.DecodeString(h.Get(Signature))
	if !a.Valid() || len(key) != 32 || len(body) > MaxBytes || len(h.Values(Timestamp)) != 1 || len(h.Values(Signature)) != 1 || err != nil || bad != nil || sec < at.Unix()-300 || sec > at.Unix()+300 || !hmac.Equal(tag, a.mac(key, stamp, body)) {
		return e, ErrEvent
	}
	if json.Unmarshal(body, &e) != nil || !delivery.MatchString(e.ID) || e.Input == nil {
		return Event{}, ErrEvent
	}
	// Require the exact SDK form, excluding duplicate and unrecognized fields.
	canonical, err := json.Marshal(e)
	if err != nil || !bytes.Equal(body, canonical) || !Portable(e.Input) {
		return Event{}, ErrEvent
	}
	return e, nil
}

func (a Address) Request(ctx context.Context, origin string, e Event, key []byte, now time.Time) (*http.Request, error) {
	kind, _, _ := strings.Cut(a.Kind, "@")
	if kind != "custom" && kind != "webhook" {
		return nil, ErrEvent
	}
	body, h, err := a.Encode(e, key, now)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, origin+a.Path(), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header = h
	req.Header.Set("Content-Type", "application/json")
	return req, nil
}
