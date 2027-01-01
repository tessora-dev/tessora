// Package bpm is the process management module of ADR 008: human tasks with
// their assignment, authority and delegation, cases and their documents, the
// review of an incident by two people and the review of an external write.
// It is optional. A binary that wants it calls Install, and the core in
// internal/store never imports it.
package bpm

import (
	"context"

	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/registry"
	"example.com/tessora/internal/store"
)

// chat maps each operation of a channel card to the task operation behind it.
var chat = map[string]string{"getChatCard": "getHumanTask", "openChatSession": "openActionSession", "claimChatTask": "claimHumanTask", "decideChatTask": "decide"}

// task serves the operations on a human task. The body of a POST is checked
// against the schema of the operation that was called, which for a card is
// the card's own.
func task(ctx context.Context, db store.Store, r store.Request) (any, error) {
	var cmd HumanCommand
	if r.Body != nil && !registry.Decode(r.Op, r.Body, &cmd) {
		return nil, kernel.ErrInput
	}
	op, session := r.Op, r.Session
	if action, card := chat[r.Op]; card {
		// A card needs no session to be read or to open one, and cannot act without one.
		if r.Op == "getChatCard" || r.Op == "openChatSession" {
			session = ""
		} else if session == "" {
			return nil, store.ErrDenied
		}
		op = action
	}
	return Human(ctx, db, r.Scope, r.Credentials, op, r.ID, r.Key, session, cmd)
}

// Install registers the module on a store and returns the store.
func Install(db store.Store) store.Store {
	operations := map[string]store.Operation{
		"reviewIncidents": func(ctx context.Context, db store.Store, r store.Request) (any, error) {
			var cmd IncidentCommand
			if !registry.Decode(r.Op, r.Body, &cmd) {
				return nil, kernel.ErrInput
			}
			return ReviewIncidents(ctx, db, r.Scope, r.Credentials, r.Key, cmd)
		},
		"reviewEffects": func(ctx context.Context, db store.Store, r store.Request) (any, error) {
			var cmd EffectCommand
			if !registry.Decode(r.Op, r.Body, &cmd) {
				return nil, kernel.ErrInput
			}
			return ReviewEffects(ctx, db, r.Scope, r.Credentials, r.Key, cmd)
		},
	}
	for _, name := range []string{"listHumanTasks", "getHumanTask", "claimHumanTask", "decide", "openActionSession", "getChatCard", "openChatSession", "claimChatTask", "decideChatTask"} {
		operations[name] = task
	}
	for name, operation := range db.Operations {
		operations[name] = operation
	}
	db.Operations = operations
	waits := map[string]store.WaitHandler{"human": tasks{}}
	for kind, handler := range db.Waits {
		waits[kind] = handler
	}
	db.Waits = waits
	if db.Cases == nil {
		db.Cases = cases{}
	}
	db.Incidents = rules(db)
	return db
}
