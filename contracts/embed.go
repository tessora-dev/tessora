// Package contracts embeds the versioned offline schema catalog.
package contracts

import "embed"

//go:embed *.schema.json openapi.json
var Schemas embed.FS
