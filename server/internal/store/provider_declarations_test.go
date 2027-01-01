package store

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ai-subscriptions/internal/providers"
)

func requireSubscriptionTypes(t *testing.T, provider providers.Provider, want ...string) {
	t.Helper()
	if len(provider.SubscriptionTypes) != len(want) {
		t.Fatalf("subscriptionTypes = %v, want %v", provider.SubscriptionTypes, want)
	}
	for i := range want {
		if provider.SubscriptionTypes[i] != want[i] {
			t.Errorf("subscriptionTypes = %v, want %v", provider.SubscriptionTypes, want)
		}
	}
}

func TestSeededBuiltinProviderDeclarations(t *testing.T) {
	s := openTestStore(t)
	list, err := s.Providers()
	if err != nil {
		t.Fatalf("Providers: %v", err)
	}
	for _, provider := range list {
		requireSubscriptionTypes(t, provider, "recurring", "one-time")
	}
	alibaba, ok := s.ProviderByID("alibaba")
	if !ok {
		t.Fatal("alibaba missing")
	}
	if !alibaba.Capabilities.Usage.Supported || alibaba.Capabilities.Usage.Adapter != "alibaba:token-plan" {
		t.Errorf("alibaba usage capability = %+v", alibaba.Capabilities.Usage)
	}
	if alibaba.Capabilities.Models.Adapter != providers.AdapterOpenAICompatible {
		t.Errorf("alibaba models capability = %+v", alibaba.Capabilities.Models)
	}
	codingPlan := alibaba.Plans[0]
	if codingPlan.Capabilities == nil || codingPlan.Capabilities.Usage == nil ||
		codingPlan.Capabilities.Usage.Supported {
		t.Errorf("alibaba coding-plan usage override = %+v, want unsupported", codingPlan.Capabilities)
	}
	tokenPlan := alibaba.Plans[1]
	if tokenPlan.Capabilities == nil || tokenPlan.Capabilities.Usage == nil ||
		!tokenPlan.Capabilities.Usage.Supported ||
		tokenPlan.Capabilities.Usage.Adapter != "alibaba:token-plan" {
		t.Errorf("alibaba token-plan usage override = %+v", tokenPlan.Capabilities)
	}
	if alibaba.CredentialFields[0].Required != true || alibaba.CredentialFields[2].Required != false {
		t.Errorf("alibaba credential required flags = %+v", alibaba.CredentialFields)
	}
	opencode, _ := s.ProviderByID("opencode")
	zen := opencode.Plans[1]
	if zen.Capabilities == nil || zen.Capabilities.Usage == nil || zen.Capabilities.Usage.Supported ||
		zen.Capabilities.Models == nil || zen.Capabilities.Models.Supported {
		t.Errorf("opencode zen overrides = %+v, want usage+models unsupported", zen.Capabilities)
	}
}

func TestCreateProviderDeclarations(t *testing.T) {
	path := filepath.Join(t.TempDir(), "providers.db")
	s, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	created, err := s.CreateProvider(ProviderInput{
		ID:                "my-relay",
		Name:              "我的中转",
		SubscriptionTypes: []string{"one-time"},
		CredentialFields: []providers.CredentialField{
			{Key: "apiKey", Label: "API Key", Type: "password", Required: true},
			{Key: "region", Label: "Region", Type: "text", Required: false},
		},
		Capabilities: &providers.Capabilities{
			Usage: providers.CapabilityDeclaration{Supported: true, Adapter: providers.AdapterScript},
		},
		ModelsAPIURL: "https://relay.example.com/v1/models",
	})
	if err != nil {
		t.Fatalf("CreateProvider: %v", err)
	}
	requireSubscriptionTypes(t, created, "one-time")
	if len(created.CredentialFields) != 2 || created.CredentialFields[0].Key != "apiKey" ||
		!created.CredentialFields[0].Required || created.CredentialFields[1].Type != "text" {
		t.Errorf("credential fields = %+v", created.CredentialFields)
	}
	if !created.Capabilities.Usage.Supported || created.Capabilities.Usage.Adapter != providers.AdapterScript {
		t.Errorf("usage capability = %+v", created.Capabilities.Usage)
	}
	if !created.Capabilities.Models.Supported || created.Capabilities.Models.Adapter != providers.AdapterOpenAICompatible {
		t.Errorf("models capability = %+v, want openai-compatible enabled by modelsApiUrl", created.Capabilities.Models)
	}
	if created.ModelsAPIURL != "https://relay.example.com/v1/models" {
		t.Errorf("modelsApiUrl = %q", created.ModelsAPIURL)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	reopened, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer reopened.Close()
	got, ok := reopened.ProviderByID("my-relay")
	if !ok {
		t.Fatal("custom provider missing after reopen")
	}
	if len(got.CredentialFields) != 2 || !got.CredentialFields[0].Required ||
		!got.Capabilities.Usage.Supported || got.Capabilities.Usage.Adapter != providers.AdapterScript ||
		!got.Capabilities.Models.Supported || got.ModelsAPIURL != "https://relay.example.com/v1/models" {
		t.Errorf("reopened provider = %+v", got)
	}
	requireSubscriptionTypes(t, got, "one-time")

	defaults, err := reopened.CreateProvider(ProviderInput{ID: "plain", Name: "Plain"})
	if err != nil {
		t.Fatalf("create defaults: %v", err)
	}
	requireSubscriptionTypes(t, defaults, "recurring", "one-time")
	if defaults.Capabilities.Usage.Supported || defaults.Capabilities.Balance.Supported ||
		defaults.Capabilities.Models.Supported || len(defaults.CredentialFields) != 0 {
		t.Errorf("default declarations = %+v / %+v", defaults.Capabilities, defaults.CredentialFields)
	}
}

func TestCreateProviderDeclarationValidation(t *testing.T) {
	s := openTestStore(t)
	base := ProviderInput{ID: "relay", Name: "Relay"}
	for _, tc := range []struct {
		name    string
		mutate  func(*ProviderInput)
		wantErr error
	}{
		{"empty subscription types", func(in *ProviderInput) { in.SubscriptionTypes = []string{} }, ErrSubscriptionTypesRequired},
		{"invalid subscription type", func(in *ProviderInput) { in.SubscriptionTypes = []string{"weekly"} }, ErrSubscriptionTypeInvalid},
		{"duplicate subscription type", func(in *ProviderInput) { in.SubscriptionTypes = []string{"recurring", "recurring"} }, ErrSubscriptionTypeDuplicate},
		{"credential key empty", func(in *ProviderInput) {
			in.CredentialFields = []providers.CredentialField{{Key: "", Label: "Key", Type: "text"}}
		}, ErrCredentialFieldKeyInvalid},
		{"credential key invalid chars", func(in *ProviderInput) {
			in.CredentialFields = []providers.CredentialField{{Key: "bad key", Label: "Key", Type: "text"}}
		}, ErrCredentialFieldKeyInvalid},
		{"credential key starting with digit", func(in *ProviderInput) {
			in.CredentialFields = []providers.CredentialField{{Key: "1key", Label: "Key", Type: "text"}}
		}, ErrCredentialFieldKeyInvalid},
		{"duplicate credential key", func(in *ProviderInput) {
			in.CredentialFields = []providers.CredentialField{
				{Key: "apiKey", Label: "A", Type: "text"},
				{Key: "apiKey", Label: "B", Type: "password"},
			}
		}, nil},
		{"credential label empty", func(in *ProviderInput) {
			in.CredentialFields = []providers.CredentialField{{Key: "apiKey", Label: " ", Type: "text"}}
		}, ErrCredentialFieldLabelRequired},
		{"credential type invalid", func(in *ProviderInput) {
			in.CredentialFields = []providers.CredentialField{{Key: "apiKey", Label: "Key", Type: "number"}}
		}, ErrCredentialFieldTypeInvalid},
		{"models URL invalid", func(in *ProviderInput) { in.ModelsAPIURL = "ftp://example.com/models" }, ErrProviderModelsURLInvalid},
		{"unknown usage adapter", func(in *ProviderInput) {
			in.Capabilities = &providers.Capabilities{Usage: providers.CapabilityDeclaration{Supported: true, Adapter: "missing"}}
		}, ErrCapabilityAdapterInvalid},
		{"usage supported without adapter", func(in *ProviderInput) {
			in.Capabilities = &providers.Capabilities{Usage: providers.CapabilityDeclaration{Supported: true}}
		}, ErrCapabilityAdapterInvalid},
		{"models capability without URL", func(in *ProviderInput) {
			in.Capabilities = &providers.Capabilities{Models: providers.CapabilityDeclaration{Supported: true, Adapter: providers.AdapterOpenAICompatible}}
		}, ErrModelsCapabilityWithoutURL},
		{"models adapter not openai-compatible", func(in *ProviderInput) {
			in.ModelsAPIURL = "https://relay.example.com/v1/models"
			in.Capabilities = &providers.Capabilities{Models: providers.CapabilityDeclaration{Supported: true, Adapter: "github"}}
		}, ErrCapabilityAdapterInvalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := base
			tc.mutate(&input)
			_, err := s.CreateProvider(input)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("err = %v, want %v", err, tc.wantErr)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "Duplicate credential field key") {
				t.Fatalf("err = %v, want duplicate key error", err)
			}
		})
	}
}

func TestUpdateProviderDeclarations(t *testing.T) {
	s := openTestStore(t)
	if _, err := s.CreateProvider(ProviderInput{ID: "relay", Name: "Relay"}); err != nil {
		t.Fatalf("create: %v", err)
	}

	types := []string{"recurring"}
	fields := []providers.CredentialField{
		{Key: "token", Label: "Token", Type: "password", Required: true},
	}
	caps := providers.Capabilities{
		Balance: providers.CapabilityDeclaration{Supported: true, Adapter: providers.AdapterScript},
	}
	modelsURL := "https://relay.example.com/v1/models"
	updated, err := s.UpdateProvider("relay", ProviderUpdates{
		SubscriptionTypes: &types,
		CredentialFields:  &fields,
		Capabilities:      &caps,
		ModelsAPIURL:      &modelsURL,
	})
	if err != nil {
		t.Fatalf("update declarations: %v", err)
	}
	requireSubscriptionTypes(t, updated, "recurring")
	if len(updated.CredentialFields) != 1 || !updated.CredentialFields[0].Required {
		t.Errorf("credential fields = %+v", updated.CredentialFields)
	}
	if !updated.Capabilities.Balance.Supported || updated.Capabilities.Balance.Adapter != providers.AdapterScript {
		t.Errorf("balance capability = %+v", updated.Capabilities.Balance)
	}
	if !updated.Capabilities.Models.Supported || updated.ModelsAPIURL != modelsURL {
		t.Errorf("models declaration = %+v url=%q", updated.Capabilities.Models, updated.ModelsAPIURL)
	}

	// Clearing the models URL disables models automatically.
	emptyURL := ""
	cleared, err := s.UpdateProvider("relay", ProviderUpdates{ModelsAPIURL: &emptyURL})
	if err != nil {
		t.Fatalf("clear models url: %v", err)
	}
	if cleared.Capabilities.Models.Supported || cleared.ModelsAPIURL != "" {
		t.Errorf("models after clearing URL = %+v url=%q", cleared.Capabilities.Models, cleared.ModelsAPIURL)
	}
	if !cleared.Capabilities.Balance.Supported {
		t.Error("clearing models URL dropped the unrelated balance capability")
	}

	// Built-in declarations are read-only; subscription types stay editable.
	if _, err := s.UpdateProvider("openai", ProviderUpdates{CredentialFields: &fields}); !errors.Is(err, ErrProviderDeclarationsReadOnly) {
		t.Errorf("builtin credential update err = %v, want ErrProviderDeclarationsReadOnly", err)
	}
	if _, err := s.UpdateProvider("openai", ProviderUpdates{ModelsAPIURL: &modelsURL}); !errors.Is(err, ErrProviderDeclarationsReadOnly) {
		t.Errorf("builtin models URL update err = %v, want ErrProviderDeclarationsReadOnly", err)
	}
	if _, err := s.UpdateProvider("openai", ProviderUpdates{Capabilities: &caps}); !errors.Is(err, ErrProviderDeclarationsReadOnly) {
		t.Errorf("builtin capabilities update err = %v, want ErrProviderDeclarationsReadOnly", err)
	}
	recurringOnly := []string{"recurring"}
	builtin, err := s.UpdateProvider("openai", ProviderUpdates{SubscriptionTypes: &recurringOnly})
	if err != nil {
		t.Fatalf("builtin subscription type update: %v", err)
	}
	requireSubscriptionTypes(t, builtin, "recurring")
}

func TestNarrowingProviderSubscriptionTypesRejectsWithConflicts(t *testing.T) {
	s := openTestStore(t)
	if _, err := s.CreateProvider(ProviderInput{
		ID: "relay", Name: "Relay", SubscriptionTypes: []string{"recurring", "one-time"},
	}); err != nil {
		t.Fatalf("create: %v", err)
	}
	recurring, err := s.CreateSubscription(SubscriptionInput{
		Name: "按月", Category: "官方订阅", Provider: "relay",
		SubscriptionType: "recurring", BillingCycle: "monthly", Price: 10,
	}, nil)
	if err != nil {
		t.Fatalf("seed recurring: %v", err)
	}
	oneTime, err := s.CreateSubscription(SubscriptionInput{
		Name: "按次", Category: "官方订阅", Provider: "relay",
		SubscriptionType: "one-time", Price: 5,
	}, nil)
	if err != nil {
		t.Fatalf("seed one-time: %v", err)
	}
	// A subscription on another provider must not block narrowing.
	if _, err := s.CreateSubscription(SubscriptionInput{
		Name: "别家", Category: "官方订阅", Provider: "openai",
		SubscriptionType: "one-time", Price: 5,
	}, nil); err != nil {
		t.Fatalf("seed other provider: %v", err)
	}

	recurringOnly := []string{"recurring"}
	_, err = s.UpdateProvider("relay", ProviderUpdates{SubscriptionTypes: &recurringOnly})
	var conflict *ProviderSubscriptionConflictError
	if !errors.As(err, &conflict) {
		t.Fatalf("err = %v, want *ProviderSubscriptionConflictError", err)
	}
	if len(conflict.Subscriptions) != 1 || conflict.Subscriptions[0].ID != oneTime.ID ||
		conflict.Subscriptions[0].Name != "按次" {
		t.Errorf("conflicts = %+v, want only the one-time subscription", conflict.Subscriptions)
	}
	unchanged, _ := s.ProviderByID("relay")
	requireSubscriptionTypes(t, unchanged, "recurring", "one-time")

	// Excluding nothing used by existing subscriptions saves fine.
	both := []string{"recurring", "one-time"}
	if _, err := s.UpdateProvider("relay", ProviderUpdates{SubscriptionTypes: &both}); err != nil {
		t.Fatalf("save both types: %v", err)
	}
	_ = recurring
}

func TestSubscriptionWritesValidateDeclaredTypes(t *testing.T) {
	s := openTestStore(t)
	if _, err := s.CreateProvider(ProviderInput{
		ID: "relay", Name: "Relay", SubscriptionTypes: []string{"recurring"},
	}); err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := s.CreateSubscription(SubscriptionInput{
		Name: "按次", Category: "官方订阅", Provider: "relay",
		SubscriptionType: "one-time", Price: 5,
	}, nil); !errors.Is(err, ErrSubscriptionTypeNotSupported) {
		t.Fatalf("create one-time err = %v, want ErrSubscriptionTypeNotSupported", err)
	}
	recurring, err := s.CreateSubscription(SubscriptionInput{
		Name: "按月", Category: "官方订阅", Provider: "relay",
		SubscriptionType: "recurring", BillingCycle: "monthly", Price: 10,
	}, nil)
	if err != nil {
		t.Fatalf("create recurring: %v", err)
	}
	oneTime := "one-time"
	if _, err := s.UpdateSubscription(recurring.ID, SubscriptionUpdates{SubscriptionType: &oneTime}, nil); !errors.Is(err, ErrSubscriptionTypeNotSupported) {
		t.Fatalf("update to one-time err = %v, want ErrSubscriptionTypeNotSupported", err)
	}
	stored, err := s.SubscriptionByID(recurring.ID)
	if err != nil || stored == nil {
		t.Fatalf("reload: %v", err)
	}
	if stored.SubscriptionType != "recurring" {
		t.Errorf("stored type = %q, want unchanged recurring", stored.SubscriptionType)
	}
	// Built-in providers declare both types, so their writes stay accepted.
	if _, err := s.CreateSubscription(SubscriptionInput{
		Name: "OpenAI 按次", Category: "官方订阅", Provider: "openai",
		SubscriptionType: "one-time", Price: 5,
	}, nil); err != nil {
		t.Fatalf("create openai one-time: %v", err)
	}
}

func TestRestoreProviderResetsDeclarations(t *testing.T) {
	s := openTestStore(t)
	recurringOnly := []string{"recurring"}
	if _, err := s.UpdateProvider("deepseek", ProviderUpdates{SubscriptionTypes: &recurringOnly}); err != nil {
		t.Fatalf("narrow builtin types: %v", err)
	}
	if _, err := s.DB().Exec(
		`UPDATE providers SET usage_adapter = 'stale' WHERE id = 'deepseek'`,
	); err != nil {
		t.Fatalf("corrupt buildin declaration: %v", err)
	}
	restored, err := s.RestoreProvider("deepseek")
	if err != nil {
		t.Fatalf("RestoreProvider: %v", err)
	}
	requireSubscriptionTypes(t, restored, "recurring", "one-time")
	if restored.Capabilities.Usage.Supported || restored.Capabilities.Usage.Adapter != "" {
		t.Errorf("restored usage = %+v, want unsupported", restored.Capabilities.Usage)
	}
	if !restored.Capabilities.Balance.Supported || restored.Capabilities.Balance.Adapter != "deepseek" {
		t.Errorf("restored balance = %+v", restored.Capabilities.Balance)
	}
	if !restored.CredentialFields[0].Required {
		t.Errorf("restored credential required = %+v", restored.CredentialFields)
	}
	// Plan overrides are restored too.
	alibaba := findSeedProvider(t, "alibaba")
	if _, err := s.DB().Exec(`UPDATE provider_plans SET usage_supported = 1, usage_adapter = 'stale' WHERE provider_id = 'alibaba' AND id = 'coding-plan'`); err != nil {
		t.Fatalf("corrupt plan override: %v", err)
	}
	restoredAlibaba, err := s.RestoreProvider("alibaba")
	if err != nil {
		t.Fatalf("restore alibaba: %v", err)
	}
	if restoredAlibaba.Plans[0].Capabilities == nil || restoredAlibaba.Plans[0].Capabilities.Usage == nil ||
		restoredAlibaba.Plans[0].Capabilities.Usage.Supported {
		t.Errorf("restored alibaba plan override = %+v, want seed %+v",
			restoredAlibaba.Plans[0].Capabilities, alibaba.Plans[0].Capabilities)
	}
}

// TestUpgradeVersion7DatabaseSyncsBuiltinDeclarations simulates an existing
// #52 database (schema version 7) with seeded built-in rows, then opens it with
// the #53 schema: migration 0008 must add the declaration columns and existing
// built-in rows must receive the seed declarations without losing user edits.
func TestUpgradeVersion7DatabaseSyncsBuiltinDeclarations(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v7.db")
	createVersion7Database(t, path)

	s, err := Open(path)
	if err != nil {
		t.Fatalf("Open upgraded database: %v", err)
	}
	defer s.Close()
	if got := s.SchemaVersion(); got != latestSchemaVersion {
		t.Fatalf("schema version = %d, want %d", got, latestSchemaVersion)
	}
	moonshot, ok := s.ProviderByID("moonshot")
	if !ok {
		t.Fatal("moonshot missing after upgrade")
	}
	if moonshot.Name != "My Moon" {
		t.Errorf("user edit overwritten by upgrade: %q", moonshot.Name)
	}
	if !moonshot.Capabilities.Usage.Supported || moonshot.Capabilities.Usage.Adapter != "moonshot:kimi-code" {
		t.Errorf("upgraded usage declaration = %+v", moonshot.Capabilities.Usage)
	}
	requireSubscriptionTypes(t, moonshot, "recurring", "one-time")
	if len(moonshot.Plans) != 1 || moonshot.Plans[0].Capabilities == nil ||
		moonshot.Plans[0].Capabilities.Models == nil ||
		moonshot.Plans[0].Capabilities.Models.Adapter != providers.AdapterOpenAICompatible {
		t.Errorf("upgraded plan override = %+v", moonshot.Plans)
	}
	if !moonshot.CredentialFields[0].Required {
		t.Errorf("upgraded credential required = %+v", moonshot.CredentialFields)
	}
}

func createVersion7Database(t *testing.T, path string) {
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
	for _, entry := range entries {
		base := filepath.Base(entry)
		if strings.Compare(base, "0008") >= 0 {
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
	if _, err := db.Exec("PRAGMA user_version = 7"); err != nil {
		t.Fatalf("set user_version 7: %v", err)
	}
	// A user-edited moonshot row as #52 seeded it (no declaration columns yet).
	if _, err := db.Exec(`INSERT INTO providers(
		id, name, description, website, balance_api_url, usage_api_url, models_api_url,
		models_require_credentials, enabled, is_builtin, sort_order, deleted_at, created_at, updated_at
	) VALUES('moonshot', 'My Moon', 'Kimi 系列', 'https://kimi.moonshot.cn',
		'https://api.moonshot.cn/v1/users/me/balance', '', 'https://api.moonshot.cn/v1/models',
		NULL, 1, 1, 0, '', '2026-01-01T00:00:00.000Z', '2026-01-01T00:00:00.000Z')`); err != nil {
		t.Fatalf("insert moonshot: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO provider_plans(provider_id, id, name, usage_api_url, models_api_url, models_require_credentials, sort_order)
		VALUES('moonshot', 'kimi-code', 'Kimi Code', 'https://api.kimi.com/coding/v1/usages', 'https://api.kimi.com/coding/v1/models', NULL, 0)`); err != nil {
		t.Fatalf("insert plan: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO provider_credential_fields(provider_id, key, label, type, sort_order)
		VALUES('moonshot', 'apiKey', 'API Key', 'password', 0)`); err != nil {
		t.Fatalf("insert credential field: %v", err)
	}
	// Provide the SQLite default user_version semantics used by migrate.
	if _, err := db.Exec("PRAGMA user_version = 7"); err != nil {
		t.Fatalf("set user_version 7: %v", err)
	}
	_ = context.Background
}
