// Package effect defines the boundary between the trusted workflow host
// and an idempotent, lookup-capable external service. No database handles,
// executable payloads or user-selected credentials cross this boundary.
package effect

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
)

type Action struct {
	Provider string // immutable and versioned, e.g. warehouse@1.0.0
	Name     string
	Digest   string // SHA-256 over approved material in the provider's archive
	Deadline int64  // exclusive Unix seconds
}

type Step struct {
	Forward Action
	Undo    *Action // nil requires independent correction, never automatic undo
}

type Request struct {
	Tenant, Namespace, Run, Release, Plan, Key string
	Position                                   int
	Reverse                                    bool
	OriginalReceipt                            string
	Action                                     Action
}

type Outcome string

const (
	Confirmed   Outcome = "CONFIRMED"
	NotExecuted Outcome = "NOT_EXECUTED"
	Unknown     Outcome = "UNKNOWN_OUTCOME"
)

// NotExecuted requires a durable, final negative receipt. A missing lookup,
// transport error, or transient rejection is always Unknown.
type Fact struct {
	Request Request
	Outcome Outcome
	Receipt string // opaque, non-secret record ID unique within the provider
}

// Prepare validates without writing. Submit must enforce durable idempotency
// by Key. Lookup never sends a write. All methods must honor context deadlines.
type Provider interface {
	Prepare(context.Context, Request) error
	Submit(context.Context, Request) (Fact, error)
	Lookup(context.Context, Request) (Fact, error)
}

var id = regexp.MustCompile(`^[a-z][a-z0-9._-]{0,63}$`)
var provider = regexp.MustCompile(`^[a-z][a-z0-9._-]{0,63}@[0-9]{1,6}\.[0-9]{1,6}\.[0-9]{1,6}$`)
var digest = regexp.MustCompile(`^[0-9a-f]{64}$`)
var ref = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._:-]{0,127}$`)

func (a Action) Valid() bool {
	return id.MatchString(a.Name) && provider.MatchString(a.Provider) && digest.MatchString(a.Digest) && a.Deadline > 0 && a.Deadline <= 253402300799
}
func (f Fact) Matches(q Request) bool {
	return f.Request == q && (f.Outcome == Confirmed || f.Outcome == NotExecuted) && ref.MatchString(f.Receipt)
}

// EvidenceDigest binds an independently archived observation to one exact
// request, including direction, original receipt and provider version.
func (f Fact) EvidenceDigest() string {
	raw, _ := json.Marshal(f)
	h := sha256.Sum256(raw)
	return hex.EncodeToString(h[:])
}

// Sealer is optional. A provider can atomically close an operation key
// forever against any late Submit, returning the preexisting fact if one
// won the race. Never implement this using a missing lookup alone.
type Sealer interface {
	Seal(context.Context, Request) (Fact, error)
}
