package providers

import (
	"encoding/json"
	"sync"
	"testing"

	"ai-subscriptions/internal/providers/seeddata"
)

// testCatalog is a read-only catalogue over the built-in seed definitions.
// Provider records now live in SQLite (ADR-0020); the seed data is the
// initialization source, so unit tests that exercise pure resolution rules use
// the same definitions without opening a database.
type testCatalog []Provider

func boolPtr(value bool) *bool { return &value }

func (c testCatalog) ProviderByID(id string) (Provider, bool) {
	for _, provider := range c {
		if provider.ID == id {
			return provider, true
		}
	}
	return Provider{}, false
}

var (
	builtinSeedOnce  sync.Once
	builtinSeedList  []Provider
	builtinSeedError error
)

func builtinSeedProviders(t *testing.T) []Provider {
	t.Helper()
	builtinSeedOnce.Do(func() {
		builtinSeedError = json.Unmarshal(seeddata.JSON(), &builtinSeedList)
	})
	if builtinSeedError != nil {
		t.Fatalf("parse built-in seed data: %v", builtinSeedError)
	}
	return builtinSeedList
}

func builtinCatalog(t *testing.T) Catalog {
	t.Helper()
	return testCatalog(builtinSeedProviders(t))
}
