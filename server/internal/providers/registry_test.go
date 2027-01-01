package providers

import (
	"bytes"
	"encoding/json"
	"testing"

	"ai-subscriptions/internal/providers/seeddata"
)

// TestBuiltinSeedDataMatchesProviderWireShape re-baselines the old
// TestDefaultProvidersJSONMatchesOldStack. The registry is no longer a Go
// constant: built-in providers are initialization data written into SQLite
// (ADR-0020), and runtime reads come from the database (pinned end to end by
// store.TestSeededProvidersMatchBuiltinSeedBaseline). This test keeps checking
// that the seed JSON and the Provider wire structs agree byte for byte —
// field order, omitempty semantics, tri-state flags and raw '&' in fangzhou
// URLs — because /api/providers must keep its established JSON shape.
func TestBuiltinSeedDataMatchesProviderWireShape(t *testing.T) {
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(builtinSeedProviders(t)); err != nil {
		t.Fatalf("encode: %v", err)
	}
	got := bytes.TrimRight(buf.Bytes(), "\n")

	if want := seeddata.JSON(); !bytes.Equal(got, want) {
		t.Errorf("seed data JSON differs from provider wire shape\n got: %s\nwant: %s", got, want)
	}
}
