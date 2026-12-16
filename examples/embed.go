// Package examples provides the fixed M1 development manifests.
package examples

import "embed"

//go:embed echo.json length.json award.json case.json agents.json
var Manifests embed.FS
