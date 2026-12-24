//go:build unix

package main

import (
	"os/signal"
	"syscall"
)

// Let a broken output pipe surface as a write error so the CLI can audit it.
func init() { signal.Ignore(syscall.SIGPIPE) }
