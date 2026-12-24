// Package m2 embeds the isolated profile migrations outside the kernel sequence.
package m2

import _ "embed"

//go:embed 001_f7.up.sql
var Up string

//go:embed 001_f7.down.sql
var Down string

//go:embed preflight.sql
var Preflight string
