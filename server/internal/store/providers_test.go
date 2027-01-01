package store

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ai-subscriptions/internal/providers"
	"ai-subscriptions/internal/providers/seeddata"
)

func marshalAligned(t *testing.T, payload any) []byte {
	t.Helper()
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(payload); err != nil {
		t.Fatalf("encode: %v", err)
	}
	return bytes.TrimRight(buf.Bytes(), "\n")
}

func seedProvidersFromJSON(t *testing.T) []providers.Provider {
	t.Helper()
	var list []providers.Provider
	if err := json.Unmarshal(seeddata.JSON(), &list); err != nil {
		t.Fatalf("unmarshal seed data: %v", err)
	}
	return list
}

// builtinSeedProvidersWithDefaults decodes the seed file and applies the
// runtime metadata every seeded row gets (enabled, built-in). #52 added those
// wire fields; the seed file still carries definition fields only.
func builtinSeedProvidersWithDefaults(t *testing.T) []providers.Provider {
	t.Helper()
	list := seedProvidersFromJSON(t)
	enabled, isBuiltin := true, true
	for i := range list {
		list[i].Enabled = &enabled
		list[i].IsBuiltin = &isBuiltin
	}
	return list
}

// TestSeededProvidersMatchBuiltinSeedBaseline re-baselines the old
// TestDefaultProvidersJSONMatchesOldStack. The registry is no longer a Go
// constant: a fresh SQLite database is seeded from the built-in initialization
// data (internal/providers/seeddata) and the catalogue reads the rows back.
// Pinning the read-back JSON to the seed baseline (plus the runtime defaults
// enabled/isBuiltin added in #52) proves the migration, seeding and rehydration
// preserve every field (order, omitempty, tri-state flags and raw '&' in
// fangzhou URLs), so /api/providers keeps its established shape.
func TestSeededProvidersMatchBuiltinSeedBaseline(t *testing.T) {
	s := openTestStore(t)

	got, err := s.Providers()
	if err != nil {
		t.Fatalf("Providers: %v", err)
	}
	gotJSON := marshalAligned(t, got)
	wantJSON := marshalAligned(t, builtinSeedProvidersWithDefaults(t))
	if !bytes.Equal(gotJSON, wantJSON) {
		t.Errorf("seeded provider JSON differs from built-in seed data\n got: %s\nwant: %s", gotJSON, wantJSON)
	}
}

func TestOpenSeedsBuiltinProvidersIdempotently(t *testing.T) {
	path := filepath.Join(t.TempDir(), "providers.db")
	s, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	first, err := s.Providers()
	if err != nil {
		t.Fatalf("Providers: %v", err)
	}
	if len(first) != 25 {
		t.Fatalf("seeded providers = %d, want 25", len(first))
	}
	if first[0].ID != "anthropic" || first[12].ID != "fangzhou" || first[24].ID != "other" {
		t.Errorf("seeded order broken: first=%q index12=%q last=%q", first[0].ID, first[12].ID, first[24].ID)
	}
	var builtin int
	if err := s.DB().QueryRow(`SELECT is_builtin FROM providers WHERE id = 'openai'`).Scan(&builtin); err != nil {
		t.Fatalf("read is_builtin: %v", err)
	}
	if builtin != 1 {
		t.Errorf("openai is_builtin = %d, want 1", builtin)
	}

	alibaba, ok := s.ProviderByID("alibaba")
	if !ok {
		t.Fatal("alibaba not found after seeding")
	}
	if len(alibaba.CredentialFields) != 4 || alibaba.CredentialFields[0].Key != "ak" {
		t.Errorf("alibaba credential fields = %#v", alibaba.CredentialFields)
	}
	if len(alibaba.Plans) != 2 || alibaba.Plans[0].ID != "coding-plan" || alibaba.Plans[1].ID != "token-plan" {
		t.Fatalf("alibaba plans = %#v", alibaba.Plans)
	}
	if alibaba.Plans[0].ModelsRequireCredentials == nil || *alibaba.Plans[0].ModelsRequireCredentials {
		t.Errorf("alibaba coding-plan modelsRequireCredentials = %v, want false", alibaba.Plans[0].ModelsRequireCredentials)
	}
	if alibaba.Plans[1].ModelsRequireCredentials != nil {
		t.Errorf("alibaba token-plan modelsRequireCredentials = %v, want nil", alibaba.Plans[1].ModelsRequireCredentials)
	}
	if _, ok := s.ProviderByID("byteDance"); !ok {
		t.Error("camelCase built-in id byteDance lost")
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	reopened, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer reopened.Close()
	second, err := reopened.Providers()
	if err != nil {
		t.Fatalf("Providers after reopen: %v", err)
	}
	if len(second) != 25 {
		t.Fatalf("providers after reopen = %d, want 25", len(second))
	}
	if !bytes.Equal(marshalAligned(t, second), marshalAligned(t, first)) {
		t.Error("second open changed the seeded provider catalogue")
	}
}

func TestProviderSeedingPreservesUserEditsAndTombstones(t *testing.T) {
	path := filepath.Join(t.TempDir(), "providers.db")
	s, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if _, err := s.DB().Exec(
		`UPDATE providers SET name = 'My OpenAI', description = 'Mine' WHERE id = 'openai'`,
	); err != nil {
		t.Fatalf("edit provider: %v", err)
	}
	if _, err := s.DB().Exec(
		`UPDATE providers SET deleted_at = '2026-01-01T00:00:00.000Z' WHERE id = 'google'`,
	); err != nil {
		t.Fatalf("tombstone provider: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	reopened, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	list, err := reopened.Providers()
	if err != nil {
		t.Fatalf("Providers: %v", err)
	}
	if len(list) != 24 {
		t.Fatalf("providers after tombstone = %d, want 24", len(list))
	}
	openai, ok := reopened.ProviderByID("openai")
	if !ok {
		t.Fatal("openai missing after reopen")
	}
	if openai.Name != "My OpenAI" || openai.Description != "Mine" {
		t.Errorf("user edit overwritten: %+v", openai)
	}
	if _, ok := reopened.ProviderByID("google"); ok {
		t.Error("tombstoned built-in google came back into the catalogue")
	}
	for _, provider := range list {
		if provider.ID == "google" {
			t.Error("tombstoned built-in google appeared in Providers()")
		}
	}
	if err := reopened.Close(); err != nil {
		t.Fatalf("Close reopen: %v", err)
	}

	again, err := Open(path)
	if err != nil {
		t.Fatalf("second reopen: %v", err)
	}
	defer again.Close()
	againList, err := again.Providers()
	if err != nil {
		t.Fatalf("Providers second reopen: %v", err)
	}
	if len(againList) != 24 {
		t.Fatalf("providers after second reopen = %d, want 24", len(againList))
	}
	openai, _ = again.ProviderByID("openai")
	if openai.Name != "My OpenAI" {
		t.Errorf("user edit lost after second reopen: %+v", openai)
	}
}

// TestProviderSeedingFillsMissingBuiltinsOnUpgrade simulates a newer binary
// whose built-in seed gained one provider: re-seeding inserts only the missing
// row (and its children) and leaves existing user-modified rows untouched.
func TestProviderSeedingFillsMissingBuiltinsOnUpgrade(t *testing.T) {
	s := openTestStore(t)
	if _, err := s.DB().Exec(`UPDATE providers SET name = 'My Moon' WHERE id = 'moonshot'`); err != nil {
		t.Fatalf("edit provider: %v", err)
	}

	seed := seedProvidersFromJSON(t)
	extended := append(seed, providers.Provider{
		ID:          "newbuiltin",
		Name:        "New Builtin",
		Description: "Added by upgrade",
		Website:     "https://example.com",
		CredentialFields: []providers.CredentialField{
			{Key: "apiKey", Label: "API Key", Type: "password"},
		},
		Plans: []providers.PlanDefinition{{ID: "basic", Name: "Basic"}},
	})
	// Simulate the upgrade seed also carrying an edited definition for an
	// existing built-in; seeding must not overwrite the stored record.
	for i := range extended {
		if extended[i].ID == "moonshot" {
			extended[i].Name = "Seed Moon"
		}
	}
	if err := s.seedProviders(context.Background(), extended); err != nil {
		t.Fatalf("seedProviders: %v", err)
	}

	moonshot, ok := s.ProviderByID("moonshot")
	if !ok {
		t.Fatal("moonshot missing")
	}
	if moonshot.Name != "My Moon" {
		t.Errorf("existing user edit overwritten: %q", moonshot.Name)
	}
	added, ok := s.ProviderByID("newbuiltin")
	if !ok {
		t.Fatal("new built-in not inserted on upgrade")
	}
	if added.Name != "New Builtin" || len(added.Plans) != 1 || added.Plans[0].ID != "basic" || len(added.CredentialFields) != 1 {
		t.Errorf("new built-in = %+v", added)
	}
	list, err := s.Providers()
	if err != nil {
		t.Fatalf("Providers: %v", err)
	}
	if len(list) != 26 {
		t.Fatalf("providers after upgrade seed = %d, want 26", len(list))
	}
}

func createVersion5Database(t *testing.T, path string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	defer db.Close()

	entries, err := filepath.Glob("migrations/*.sql")
	if err != nil {
		t.Fatalf("glob migrations: %v", err)
	}
	// Apply only the five migrations that predate the provider tables.
	for _, entry := range entries {
		base := filepath.Base(entry)
		if strings.Compare(base, "0006") >= 0 {
			continue
		}
		raw, err := os.ReadFile(entry)
		if err != nil {
			t.Fatalf("read %s: %v", entry, err)
		}
		for _, statement := range splitStatements(string(raw)) {
			if _, err := db.Exec(statement); err != nil {
				t.Fatalf("apply %s statement %q: %v", base, firstLine(statement), err)
			}
		}
	}
	if _, err := db.Exec("PRAGMA user_version = 5"); err != nil {
		t.Fatalf("set user_version 5: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO subscriptions(
		id, name, category, provider, provider_custom, subscription_type, billing_cycle,
		price, start_date, renewal_date, status, notes, credentials, balance_currency,
		plan_id, created_at, updated_at
	) VALUES('legacy-sub', 'Existing', '官方订阅', 'moonshot', '', 'recurring', 'monthly',
		30, '', '', 'active', '', 'ciphertext-as-is', '', 'kimi-code',
		'2024-01-01T00:00:00.000Z', '2024-01-01T00:00:00.000Z')`); err != nil {
		t.Fatalf("insert existing subscription: %v", err)
	}
}

func TestOpenUpgradesVersion5DatabaseWithBuiltinProviders(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	createVersion5Database(t, path)

	s, err := Open(path)
	if err != nil {
		t.Fatalf("Open upgraded database: %v", err)
	}
	defer s.Close()

	if got := s.SchemaVersion(); got != latestSchemaVersion {
		t.Fatalf("schema version = %d, want %d", got, latestSchemaVersion)
	}
	got, err := s.Providers()
	if err != nil {
		t.Fatalf("Providers: %v", err)
	}
	if !bytes.Equal(marshalAligned(t, got), marshalAligned(t, builtinSeedProvidersWithDefaults(t))) {
		t.Error("upgraded database providers differ from the built-in seed data")
	}
	sub, err := s.SubscriptionByID("legacy-sub")
	if err != nil {
		t.Fatalf("SubscriptionByID: %v", err)
	}
	if sub == nil {
		t.Fatal("existing subscription lost during provider migration")
	}
	if sub.Provider != "moonshot" || sub.PlanID != "kimi-code" || sub.Credentials != "ciphertext-as-is" {
		t.Errorf("existing subscription changed: %+v", sub)
	}
}

type fakeProviderCatalog []providers.Provider

func (c fakeProviderCatalog) Providers() ([]providers.Provider, error) { return c, nil }

func (c fakeProviderCatalog) ProviderByID(id string) (providers.Provider, bool) {
	for _, provider := range c {
		if provider.ID == id {
			return provider, true
		}
	}
	return providers.Provider{}, false
}

func TestPlanResolutionReadsDatabaseProviders(t *testing.T) {
	s := openTestStore(t)

	// Adding a second plan to moonshot in the database turns the implicitly
	// assigned single-plan provider into a multi-plan provider.
	if _, err := s.DB().Exec(
		`INSERT INTO provider_plans(provider_id, id, name, sort_order) VALUES('moonshot', 'pro', 'Pro', 1)`,
	); err != nil {
		t.Fatalf("insert plan: %v", err)
	}
	_, err := s.CreateSubscription(SubscriptionInput{
		Name: "Monthly", Category: "官方订阅", Provider: "moonshot",
		SubscriptionType: "recurring", BillingCycle: "monthly",
	}, nil)
	if err == nil || !strings.Contains(err.Error(), "has multiple plans; planId is required") {
		t.Fatalf("create without planId err = %v, want multi-plan error from DB", err)
	}
	created, err := s.CreateSubscription(SubscriptionInput{
		Name: "Monthly pro", Category: "官方订阅", Provider: "moonshot", PlanID: "pro",
		SubscriptionType: "recurring", BillingCycle: "monthly",
	}, nil)
	if err != nil {
		t.Fatalf("create with DB plan: %v", err)
	}
	if created.PlanID != "pro" {
		t.Errorf("planId = %q, want pro", created.PlanID)
	}

	update := "pro"
	updated, err := s.UpdateSubscription(created.ID, SubscriptionUpdates{PlanID: &update}, nil)
	if err != nil {
		t.Fatalf("update with DB plan: %v", err)
	}
	if updated == nil || updated.PlanID != "pro" {
		t.Errorf("updated planId = %+v, want pro", updated)
	}
}

func TestPlanResolutionUsesInjectedProviderCatalog(t *testing.T) {
	catalog := fakeProviderCatalog{
		{
			ID:   "solo",
			Name: "Solo",
			Plans: []providers.PlanDefinition{
				{ID: "only", Name: "Only"},
			},
		},
	}
	s, err := Open(filepath.Join(t.TempDir(), "injected.db"),
		WithoutLegacyImport(), WithProviderCatalog(catalog))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()

	created, err := s.CreateSubscription(SubscriptionInput{
		Name: "Injected", Category: "官方订阅", Provider: "solo",
		SubscriptionType: "recurring", BillingCycle: "monthly",
	}, nil)
	if err != nil {
		t.Fatalf("CreateSubscription: %v", err)
	}
	if created.PlanID != "only" {
		t.Errorf("planId = %q, want only from injected catalogue", created.PlanID)
	}
}

// TestOpenSeedsProvidersAfterLegacyImport ensures an upgraded old-stack data
// directory still gets the built-in catalogue: legacy JSON owns subscriptions
// and categories, but providers never existed there and must be seeded.
func TestOpenSeedsProvidersAfterLegacyImport(t *testing.T) {
	dir := t.TempDir()
	legacy := `{"subscriptions":[{"id":"legacy-1","name":"Legacy","category":"官方订阅","provider":"openai","subscriptionType":"recurring","billingCycle":"monthly","price":20,"status":"active","createdAt":"2024-01-01T00:00:00.000Z","updatedAt":"2024-01-01T00:00:00.000Z"}],"categories":["官方订阅"]}`
	if err := os.WriteFile(filepath.Join(dir, "subscriptions.json"), []byte(legacy), 0o600); err != nil {
		t.Fatalf("write legacy subscriptions: %v", err)
	}

	s := openStoreIn(t, dir)
	list, err := s.Providers()
	if err != nil {
		t.Fatalf("Providers: %v", err)
	}
	if len(list) != 25 {
		t.Fatalf("providers after legacy import = %d, want 25", len(list))
	}
	sub, err := s.SubscriptionByID("legacy-1")
	if err != nil || sub == nil {
		t.Fatalf("legacy subscription = %+v, err = %v", sub, err)
	}
	if sub.Provider != "openai" {
		t.Errorf("legacy subscription provider = %q, want openai", sub.Provider)
	}
}
