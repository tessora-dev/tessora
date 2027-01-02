//go:build !core

package main

import (
	"example.com/tessora/internal/bpm"
	"example.com/tessora/internal/store"
)

// composition names what this build links on top of the orchestration core
// (ADR 008). This file is the default build: the core with the process
// management module. Build with -tags core for the core alone, which
// compose_core.go describes.
const composition = "bpm"

// reviews says whether the build has the review of an incident by two
// people, which the reconciliation key turns on.
const reviews = true

func compose(db store.Store) store.Store { return bpm.Install(db) }
