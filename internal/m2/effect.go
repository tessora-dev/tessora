package m2

import (
	"context"
	"encoding/json"
	"errors"

	"example.com/tessora/internal/native"
	"github.com/jackc/pgx/v5"
)

// The adapter owns provider I/O and validates provider receipts independently.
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
	human     humanBoundary
	provider  effectProvider
	permitted func(effectIntent) bool
	safety    func() health
	audit     func(tx *transaction, intent effectIntent, action, outcome, receipt string) error
}

func (s effects) deliver(ctx context.Context, g gate, form []byte, version int64, i effectIntent) (string, error) {
	if s.role != "case" || s.provider == nil || !json.Valid(i.Payload) || !digestPattern.MatchString(i.Admission) || s.audit == nil || s.permitted == nil || i.Target != g.Target || !digestPattern.MatchString(i.Key) || !digestPattern.MatchString(i.Operation) {
		return "", denied
	}
	command := native.Digest(i)
	send, fenced := false, false
	var receipt string
	actor := "effect"
	record := func(t *transaction, phase, proof string) error {
		return t.exec(`insert into receipts values($1,$2,$3,$4,$5,$6,$7,$8)`, s.tenant, s.ns, actor, phase, i.Key, i.Key[7:], command, obj{"evidence": proof})
	}
	read := func(t *transaction, phase string) (string, error) {
		var cmd, prior string
		err := t.row(`select command,response->>'evidence' from receipts where actor=$1 and operation=$2 and target=$3 and key=$4`, actor, phase, i.Key, i.Key[7:]).Scan(&cmd, &prior)
		if err == nil && cmd != command {
			return "", conflict
		}
		return prior, err
	}
	e := s.with(ctx, func(t *transaction) error {
		if e := t.lock(false, "m2.command", i.Key); e != nil {
			return e
		}
		if e := t.human(s.human, g, "effect", version, form, nil); e != nil {
			if errors.Is(e, denied) {
				fenced = true
				return s.audit(t, i, "send", "fence", command)
			}
			return e
		}
		if !s.permitted(i) {
			return denied
		}
		_, e := read(t, "effect_intent")
		if errors.Is(e, pgx.ErrNoRows) {
			if s.safety == nil || !s.safety().dispatchable() {
				return denied
			}
			if e := s.audit(t, i, "send", "allow", command); e != nil {
				return e
			}
			send = true
			return record(t, "effect_intent", i.Admission)
		}
		if e != nil {
			return e
		}
		receipt, e = read(t, "effect_receipt")
		if errors.Is(e, pgx.ErrNoRows) {
			return nil
		}
		return e
	})
	if e != nil {
		return "", e
	}
	if fenced {
		return "", denied
	}
	if receipt != "" {
		return receipt, nil
	}
	if send {
		receipt, e = s.provider.submit(ctx, i.Key, i.Payload)
	} else {
		receipt, e = s.provider.lookup(ctx, i.Key, native.Digest(json.RawMessage(i.Payload)))
	}
	if e != nil || !digestPattern.MatchString(receipt) {
		return "", unknownUsage
	}
	e = s.with(ctx, func(t *transaction) error {
		if e := t.lock(false, "m2.command", i.Key); e != nil {
			return e
		}
		prior, e := read(t, "effect_receipt")
		if errors.Is(e, pgx.ErrNoRows) {
			// Record the verified external proof atomically with its disposition.
			// A rollback here preserves the original lookup-only intent.
			if err := s.audit(t, i, "reconcile", "allow", receipt); err != nil {
				return err
			}
			return record(t, "effect_receipt", receipt)
		}
		if e != nil {
			return e
		}
		if prior != receipt {
			return conflict
		}
		return nil
	})
	if e != nil {
		return "", e
	}
	return receipt, nil
}
