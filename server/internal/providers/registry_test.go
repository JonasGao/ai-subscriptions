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
// URLs — because /api/providers must keep its established JSON shape. #52 added
// the runtime metadata fields enabled/isBuiltin; they are pointer+omitempty so
// the definition-only seed file stays unchanged while database rows serialise
// them.
func TestBuiltinSeedDataMatchesProviderWireShape(t *testing.T) {
	seed := builtinSeedProviders(t)

	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(seed); err != nil {
		t.Fatalf("encode: %v", err)
	}
	got := bytes.TrimRight(buf.Bytes(), "\n")
	if want := seeddata.JSON(); !bytes.Equal(got, want) {
		t.Errorf("seed data JSON differs from Provider wire shape\n got: %s\nwant: %s", got, want)
	}

	enabled, isBuiltin := true, true
	withDefaults := make([]Provider, len(seed))
	for i, provider := range seed {
		provider.Enabled = &enabled
		provider.IsBuiltin = &isBuiltin
		withDefaults[i] = provider
	}
	encoded, err := json.Marshal(withDefaults[0])
	if err != nil {
		t.Fatalf("marshal with defaults: %v", err)
	}
	if !bytes.Contains(encoded, []byte(`"enabled":true,"isBuiltin":true`)) {
		t.Errorf("runtime defaults not serialised: %s", encoded)
	}
}
