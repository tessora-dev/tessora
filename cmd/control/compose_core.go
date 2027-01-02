//go:build core

package main

import "example.com/tessora/internal/store"

// The orchestration core alone (ADR 008). This build links no module:
// tests/check_architecture.py fails if it does. It has no human task, no
// case and no review by two people, so it refuses a reconciliation key, and
// one operator may close an incident as failed. A scope that requires two
// people is refused by the core itself: this build does not become ready
// there.
const composition = "core"

const reviews = false

func compose(db store.Store) store.Store { return db }
