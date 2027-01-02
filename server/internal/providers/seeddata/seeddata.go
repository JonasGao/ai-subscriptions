// Package seeddata holds the built-in provider definitions used only as
// initialization data (ADR-0020). Seeding writes them into SQLite on first
// start and fills missing ids on upgrade; all runtime reads come from the
// database, never from this package.
//
// The data is embedded JSON rather than Go registry constants so the store can
// seed without reading a code registry, and so the exact wire-shaped definitions
// stay in one place. It imports no internal packages, which also lets the
// providers tests parse the same seed data without an import cycle.
package seeddata

import _ "embed"

//go:embed providers.json
var providersJSON []byte

// JSON returns the built-in provider definitions as JSON. Callers must not
// mutate the returned slice.
func JSON() []byte { return providersJSON }
