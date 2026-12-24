package m2

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"example.com/tessora/internal/native"
	"github.com/jackc/pgx/v5"
)

type effectIncident string

const (
	effectInFlight     effectIncident = "IN_FLIGHT"
	effectSkipped      effectIncident = "SEND_SKIPPED"
	effectUnknown      effectIncident = "UNKNOWN"
	effectManualReview effectIncident = "MANUAL_REVIEW"
)

func (i effectIncident) Error() string { return "effect: " + string(i) }

// Provider I/O returns untrusted evidence. A separately enrolled verifier
// checks both submission replies and lookup results before confirmation.
// A durable intent is a possible send. Existing intents are lookup-only.
type effectProvider interface {
	submit(context.Context, string, []byte) (string, error)
	lookup(context.Context, string, string) (string, error)
}
type effectIntent struct {
	Operation, Key, Target, Admission string
	Payload                           []byte
}
type effects struct {
	store
	human           humanBoundary
	provider        effectProvider
	leaseStart      func() time.Time
	verifyReceipt   func(tenant, namespace string, i effectIntent, raw string) string
	permitted       func(effectIntent) bool
	recoveryAllowed func(*transaction, effectIntent) bool
	safety          func() health
	audit           func(tx *transaction, intent effectIntent, action, outcome, receipt string) error
}

func (s effects) deliver(ctx context.Context, g gate, form []byte, version int64, i effectIntent) (string, error) {
	return s.disposition(ctx, g, form, version, i, false)
}

// recoverEffect is lookup-only and requires independent service authority.
// No recovery grant can create an intent, even when the human gate is live.
func (s effects) recoverEffect(ctx context.Context, i effectIntent) (string, error) {
	return s.disposition(ctx, gate{}, nil, 0, i, true)
}

func (s effects) disposition(ctx context.Context, g gate, form []byte, version int64, i effectIntent, recovery bool) (string, error) {
	if s.role != "case" || s.provider == nil || s.verifyReceipt == nil || !json.Valid(i.Payload) || !digestPattern.MatchString(i.Admission) || s.audit == nil || (!recovery && (s.permitted == nil || i.Target != g.Target)) || !digestPattern.MatchString(i.Key) || !digestPattern.MatchString(i.Operation) {
		return "", denied
	}
	if !recovery && (s.human.tenant != s.tenant || s.human.ns != s.ns) {
		return "", denied
	}
	command := native.Digest(i)
	send, fenced, grace := false, false, false
	var receipt string
	var deadline time.Time
	actor := "effect"
	// A refused admission has no send attempt. Commit only its scoped
	// fence, binding the check to the command without exposing health data.
	refuseAdmission := func(t *transaction, check string) error {
		fenced = true
		summary := i
		summary.Payload = nil
		return s.audit(t, summary, "admit", "fence", native.Digest([]string{command, check}))
	}
	record := func(t *transaction, phase string, response obj) error {
		return t.exec(`insert into receipts values($1,$2,$3,$4,$5,$6,$7,$8)`, s.tenant, s.ns, actor, phase, i.Key, i.Key[7:], command, response)
	}
	read := func(t *transaction, phase string) (string, error) {
		var cmd, prior string
		var verified bool
		err := t.row(`select command,response->>'evidence',response @> '{"verified":true}' from receipts where actor=$1 and operation=$2 and target=$3 and key=$4`, actor, phase, i.Key, i.Key[7:]).Scan(&cmd, &prior, &verified)
		if err == nil && cmd != command {
			return "", conflict
		}
		if err == nil && phase == "effect_receipt" && !verified {
			return "", effectManualReview
		}
		return prior, err
	}
	e := s.with(ctx, func(t *transaction) error {
		if e := t.lock(false, "m2.command", i.Key); e != nil {
			return e
		}
		if recovery {
			if e := t.lock(true, "m2.scope.barrier"); e != nil {
				return e
			}
			if s.recoveryAllowed == nil || !s.recoveryAllowed(t, i) {
				return denied
			}
		} else {
			if e := t.human(s.human, g, "effect", version, form, nil); e != nil {
				if errors.Is(e, denied) {
					fenced = true
					return s.audit(t, i, "send", "fence", command)
				}
				return e
			}
			if !s.permitted(i) {
				return refuseAdmission(t, "service")
			}
		}
		_, e := read(t, "effect_intent")
		if errors.Is(e, pgx.ErrNoRows) {
			if recovery {
				return denied
			}
			if s.safety == nil || !s.safety().dispatchable() {
				return refuseAdmission(t, "safety")
			}
			if e := s.audit(t, i, "send", "allow", command); e != nil {
				return e
			}
			// Start the local monotonic deadline before sampling the DB.
			// A slow commit consumes the lease regardless of wall-clock skew.
			start := time.Now()
			if s.leaseStart != nil {
				if earlier := s.leaseStart(); earlier.Before(start) {
					start = earlier
				}
			}
			deadline = start.Add(5 * time.Second)
			var sendUntil time.Time
			if err := t.row("select clock_timestamp()+interval '5 seconds'").Scan(&sendUntil); err != nil {
				return err
			}
			send = true
			return record(t, "effect_intent", obj{"evidence": i.Admission, "sendUntil": sendUntil.UTC()})
		}
		if e != nil {
			return e
		}
		receipt, e = read(t, "effect_receipt")
		if !errors.Is(e, pgx.ErrNoRows) {
			if e == nil && !digestPattern.MatchString(receipt) {
				return conflict
			}
			return e
		}
		if _, err := read(t, "effect_skipped"); err == nil {
			return effectSkipped
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		// An ambiguous reply ends the send lease early. Give legacy intents
		// one durable grace period from their first recovery observation.
		if _, err := read(t, "effect_unknown"); errors.Is(err, pgx.ErrNoRows) {
			var inFlight *bool
			if err = t.row(`select clock_timestamp() < max((response->>'sendUntil')::timestamptz)
			 from receipts where actor=$1 and operation in ('effect_intent','effect_grace')
			 and target=$2 and key=$3 and command=$4`, actor, i.Key, i.Key[7:], command).Scan(&inFlight); err != nil {
				return err
			}
			if inFlight == nil {
				var until time.Time
				if err := t.row("select clock_timestamp()+interval '5 seconds'").Scan(&until); err != nil {
					return err
				}
				grace = true
				return record(t, "effect_grace", obj{"evidence": i.Operation, "sendUntil": until.UTC()})
			}
			if *inFlight {
				return effectInFlight
			}
		} else if err != nil {
			return err
		}
		// Reserve the sole lookup before provider I/O. Even a crash after
		// reservation exhausts it. Only a verified receipt supersedes this
		// fallback, including when a concurrent submission finishes late.
		_, e = read(t, "effect_lookup")
		if e == nil {
			return effectManualReview
		}
		if !errors.Is(e, pgx.ErrNoRows) {
			return e
		}
		return record(t, "effect_lookup", obj{"evidence": i.Operation, "ifUnconfirmed": effectManualReview})
	})
	if e != nil {
		return "", e
	}
	if grace {
		return "", effectInFlight
	}
	if fenced {
		return "", denied
	}
	if receipt != "" {
		return receipt, nil
	}
	skipped := false
	if send {
		sendCtx, cancel := context.WithDeadline(ctx, deadline)
		defer cancel()
		if e = sendCtx.Err(); e == nil {
			receipt, e = s.provider.submit(sendCtx, i.Key, i.Payload)
		} else {
			skipped = true
		}
	} else {
		lookupCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		receipt, e = s.provider.lookup(lookupCtx, i.Key, native.Digest(json.RawMessage(i.Payload)))
	}
	if e == nil {
		receipt = s.verifyReceipt(s.tenant, s.ns, i, receipt)
	}
	uncertain := e != nil || !digestPattern.MatchString(receipt)
	var incident effectIncident
	// A provider timeout can cancel the request. Bound the independent
	// disposition transaction so cancellation cannot erase the outcome.
	finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	e = s.with(finish, func(t *transaction) error {
		if e := t.lock(false, "m2.command", i.Key); e != nil {
			return e
		}
		prior, e := read(t, "effect_receipt")
		if errors.Is(e, pgx.ErrNoRows) {
			if uncertain {
				if skipped {
					incident = effectSkipped
					return record(t, "effect_skipped", obj{"evidence": i.Operation, "state": incident})
				}
				if send {
					if _, err := read(t, "effect_lookup"); err == nil {
						incident = effectManualReview
						return nil
					} else if !errors.Is(err, pgx.ErrNoRows) {
						return err
					}
				}
				phase := "effect_unknown"
				incident = effectUnknown
				if !send {
					phase = "effect_incident"
					incident = effectManualReview
				}
				return record(t, phase, obj{"evidence": i.Operation, "state": incident})
			}
			// Record the verified external proof atomically with its disposition.
			if err := s.audit(t, i, "reconcile", "allow", receipt); err != nil {
				return err
			}
			// Retain the history. The committed proof is authoritative
			// over an earlier inconclusive lookup on every subsequent read.
			proof := obj{"evidence": receipt, "verified": true}
			if _, err := read(t, "effect_incident"); err == nil {
				// Append a terminal disposition without rewriting history.
				if err := record(t, "effect_resolution", obj{"evidence": receipt, "state": "RESOLVED", "incident": "effect_incident"}); err != nil {
					return err
				}
				proof["supersedes"] = "effect_incident"
			} else if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			return record(t, "effect_receipt", proof)
		}
		if e != nil {
			return e
		}
		if !digestPattern.MatchString(prior) || (!uncertain && prior != receipt) {
			return conflict
		}
		receipt = prior
		return nil
	})
	if e != nil {
		return "", e
	}
	if incident != "" {
		return "", incident
	}
	return receipt, nil
}
