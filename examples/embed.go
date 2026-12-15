// Package examples provides the fixed M1 development manifests.
package examples

import "embed"

//go:embed echo.json length.json
var Manifests embed.FS
