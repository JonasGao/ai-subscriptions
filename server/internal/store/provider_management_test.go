package store

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"ai-subscriptions/internal/providers"
)

func flagValue(p *bool) bool { return p != nil && *p }

func TestCreateProviderValidatesIDAndDisplayFields(t *testing.T) {
	s := openTestStore(t)

	for _, tc := range []struct {
		name    string
		input   ProviderInput
		wantErr error
	}{
		{"missing id", ProviderInput{ID: "", Name: "Relay"}, ErrProviderIDRequired},
		{"id with slash", ProviderInput{ID: "a/b", Name: "Relay"}, ErrProviderIDInvalid},
		{"id with dot", ProviderInput{ID: "../evil", Name: "Relay"}, ErrProviderIDInvalid},
		{"id with space", ProviderInput{ID: "my relay", Name: "Relay"}, ErrProviderIDInvalid},
		{"id with unicode", ProviderInput{ID: "中转站", Name: "Relay"}, ErrProviderIDInvalid},
		{"id too long", ProviderInput{ID: strings.Repeat("a", 65), Name: "Relay"}, ErrProviderIDInvalid},
		{"missing name", ProviderInput{ID: "my-relay", Name: "  "}, ErrProviderNameRequired},
		{"invalid website", ProviderInput{ID: "my-relay", Name: "Relay", Website: "not-a-url"}, ErrProviderWebsiteInvalid},
		{"existing builtin id", ProviderInput{ID: "openai", Name: "Relay"}, ErrProviderExists},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := s.CreateProvider(tc.input)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
		})
	}
}

func TestCreateProviderPersistsCustomProvider(t *testing.T) {
	path := filepath.Join(t.TempDir(), "providers.db")
	s, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	created, err := s.CreateProvider(ProviderInput{
		ID:          "My-Relay_2",
		Name:        "  我的中转  ",
		Description: "自建 API",
		Website:     "https://relay.example.com",
	})
	if err != nil {
		t.Fatalf("CreateProvider: %v", err)
	}
	if created.ID != "My-Relay_2" || created.Name != "我的中转" || created.Description != "自建 API" ||
		created.Website != "https://relay.example.com" {
		t.Errorf("created = %+v", created)
	}
	if !flagValue(created.Enabled) || flagValue(created.IsBuiltin) || created.Deleted {
		t.Errorf("created flags = enabled:%v builtin:%v deleted:%v, want true/false/false",
			flagValue(created.Enabled), flagValue(created.IsBuiltin), created.Deleted)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	reopened, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer reopened.Close()
	got, ok := reopened.ProviderByID("My-Relay_2")
	if !ok {
		t.Fatal("custom provider missing after reopen")
	}
	if got.Name != "我的中转" || flagValue(got.IsBuiltin) || !flagValue(got.Enabled) {
		t.Errorf("reopened = %+v", got)
	}
	list, err := reopened.Providers()
	if err != nil {
		t.Fatalf("Providers: %v", err)
	}
	if list[len(list)-1].ID != "My-Relay_2" {
		t.Errorf("custom provider not appended last: %q", list[len(list)-1].ID)
	}
}

func TestUpdateProviderEditsDisplayFieldsAndEnabled(t *testing.T) {
	path := filepath.Join(t.TempDir(), "providers.db")
	s, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	name := "  OpenAI 自建  "
	description := "我的描述"
	website := ""
	updated, err := s.UpdateProvider("openai", ProviderUpdates{
		Name: &name, Description: &description, Website: &website,
	})
	if err != nil {
		t.Fatalf("UpdateProvider: %v", err)
	}
	if updated.ID != "openai" || updated.Name != "OpenAI 自建" || updated.Description != "我的描述" ||
		updated.Website != "" || !flagValue(updated.IsBuiltin) || !flagValue(updated.Enabled) {
		t.Errorf("updated = %+v", updated)
	}

	disabled := false
	updated, err = s.UpdateProvider("openai", ProviderUpdates{Enabled: &disabled})
	if err != nil {
		t.Fatalf("disable: %v", err)
	}
	if flagValue(updated.Enabled) {
		t.Error("provider still enabled after disabling")
	}
	// Disabled providers stay in the catalogue so existing subscriptions keep
	// resolving their name, plan and queries.
	if _, ok := s.ProviderByID("openai"); !ok {
		t.Error("disabled provider dropped from ProviderByID")
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	reopened, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer reopened.Close()
	got, ok := reopened.ProviderByID("openai")
	if !ok {
		t.Fatal("openai missing after reopen")
	}
	if got.Name != "OpenAI 自建" || got.Description != "我的描述" || flagValue(got.Enabled) {
		t.Errorf("persisted update lost: %+v", got)
	}

	badWebsite := "ftp://example.com"
	if _, err := reopened.UpdateProvider("openai", ProviderUpdates{Website: &badWebsite}); !errors.Is(err, ErrProviderWebsiteInvalid) {
		t.Errorf("invalid website err = %v, want %v", err, ErrProviderWebsiteInvalid)
	}
	blankName := "   "
	if _, err := reopened.UpdateProvider("openai", ProviderUpdates{Name: &blankName}); !errors.Is(err, ErrProviderNameRequired) {
		t.Errorf("blank name err = %v, want %v", err, ErrProviderNameRequired)
	}
	if _, err := reopened.UpdateProvider("missing", ProviderUpdates{Name: &name}); !errors.Is(err, ErrProviderNotFound) {
		t.Errorf("unknown id err = %v, want %v", err, ErrProviderNotFound)
	}
}

func TestDeleteProviderRulesAndPersistence(t *testing.T) {
	t.Run("custom provider is removed and its id can be reused", func(t *testing.T) {
		s := openTestStore(t)
		if _, err := s.CreateProvider(ProviderInput{ID: "temp-relay", Name: "临时中转"}); err != nil {
			t.Fatalf("create: %v", err)
		}
		if err := s.DeleteProvider("temp-relay"); err != nil {
			t.Fatalf("delete: %v", err)
		}
		if _, ok := s.ProviderByID("temp-relay"); ok {
			t.Fatal("deleted custom provider still readable")
		}
		if _, err := s.CreateProvider(ProviderInput{ID: "temp-relay", Name: "重建中转"}); err != nil {
			t.Fatalf("recreate after delete: %v", err)
		}
	})

	t.Run("builtin provider leaves a tombstone across restarts", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "providers.db")
		s, err := Open(path)
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		if err := s.DeleteProvider("google"); err != nil {
			t.Fatalf("delete builtin: %v", err)
		}
		if _, ok := s.ProviderByID("google"); ok {
			t.Fatal("deleted builtin still readable")
		}
		included, err := s.ProvidersIncludingDeleted()
		if err != nil {
			t.Fatalf("ProvidersIncludingDeleted: %v", err)
		}
		found := false
		for _, provider := range included {
			if provider.ID == "google" {
				found = true
				if !provider.Deleted {
					t.Error("tombstoned google not marked deleted")
				}
			}
		}
		if !found {
			t.Error("tombstoned builtin google missing from ProvidersIncludingDeleted")
		}
		if err := s.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
		reopened, err := Open(path)
		if err != nil {
			t.Fatalf("reopen: %v", err)
		}
		defer reopened.Close()
		if _, ok := reopened.ProviderByID("google"); ok {
			t.Fatal("deleted builtin resurrected on restart")
		}
		for _, provider := range mustProviders(t, reopened) {
			if provider.ID == "google" {
				t.Fatal("deleted builtin resurrected in Providers()")
			}
		}
		if _, err := reopened.CreateProvider(ProviderInput{ID: "google", Name: "重复 id"}); !errors.Is(err, ErrProviderExists) {
			t.Errorf("reusing tombstoned builtin id err = %v, want %v", err, ErrProviderExists)
		}
	})

	t.Run("missing id reports not found", func(t *testing.T) {
		s := openTestStore(t)
		if err := s.DeleteProvider("missing"); !errors.Is(err, ErrProviderNotFound) {
			t.Errorf("err = %v, want %v", err, ErrProviderNotFound)
		}
	})
}

func TestDeleteProviderRefusesWhenReferenced(t *testing.T) {
	s := openTestStore(t)
	if _, err := s.CreateSubscription(SubscriptionInput{
		Name: "月之暗面订阅", Category: "官方订阅", Provider: "moonshot",
		SubscriptionType: "recurring", BillingCycle: "monthly", Price: 20,
	}, nil); err != nil {
		t.Fatalf("seed subscription: %v", err)
	}
	if _, err := s.CreateTool(ToolInput{
		Name: "Kimi 工具", Category: "官方订阅", Provider: "moonshot",
	}); err != nil {
		t.Fatalf("seed tool: %v", err)
	}

	err := s.DeleteProvider("moonshot")
	var inUse *ProviderInUseError
	if !errors.As(err, &inUse) {
		t.Fatalf("err = %v, want *ProviderInUseError", err)
	}
	if len(inUse.Subscriptions) != 1 || inUse.Subscriptions[0].Name != "月之暗面订阅" || inUse.Subscriptions[0].ID == "" {
		t.Errorf("subscription refs = %+v", inUse.Subscriptions)
	}
	if len(inUse.Tools) != 1 || inUse.Tools[0].Name != "Kimi 工具" || inUse.Tools[0].ID == "" {
		t.Errorf("tool refs = %+v", inUse.Tools)
	}
	if _, ok := s.ProviderByID("moonshot"); !ok {
		t.Error("referenced provider was deleted")
	}
}

func TestRestoreProviderResetsBuiltinToSeedData(t *testing.T) {
	s := openTestStore(t)

	name := "改过的名字"
	description := "改过的描述"
	disabled := false
	if _, err := s.UpdateProvider("alibaba", ProviderUpdates{
		Name: &name, Description: &description, Enabled: &disabled,
	}); err != nil {
		t.Fatalf("edit builtin: %v", err)
	}
	if _, err := s.DB().Exec(`UPDATE providers SET website = 'https://evil.example' WHERE id = 'alibaba'`); err != nil {
		t.Fatalf("edit builtin website: %v", err)
	}
	if _, err := s.DB().Exec(`DELETE FROM provider_plans WHERE provider_id = 'alibaba'`); err != nil {
		t.Fatalf("remove builtin plans: %v", err)
	}
	if err := s.DeleteProvider("alibaba"); err != nil {
		t.Fatalf("delete builtin: %v", err)
	}

	restored, err := s.RestoreProvider("alibaba")
	if err != nil {
		t.Fatalf("RestoreProvider: %v", err)
	}
	seedAlibaba := findSeedProvider(t, "alibaba")
	if restored.Name != seedAlibaba.Name || restored.Description != seedAlibaba.Description ||
		restored.Website != seedAlibaba.Website {
		t.Errorf("restored display = %+v, want %+v", restored, seedAlibaba)
	}
	if !flagValue(restored.Enabled) || restored.Deleted || !flagValue(restored.IsBuiltin) {
		t.Errorf("restored flags = enabled:%v deleted:%v builtin:%v",
			flagValue(restored.Enabled), restored.Deleted, flagValue(restored.IsBuiltin))
	}
	if len(restored.Plans) != len(seedAlibaba.Plans) {
		t.Fatalf("restored plans = %+v, want %+v", restored.Plans, seedAlibaba.Plans)
	}
	for i := range seedAlibaba.Plans {
		if restored.Plans[i].ID != seedAlibaba.Plans[i].ID ||
			restored.Plans[i].UsageAPIURL != seedAlibaba.Plans[i].UsageAPIURL {
			t.Errorf("restored plan %d = %+v, want %+v", i, restored.Plans[i], seedAlibaba.Plans[i])
		}
	}
	if len(restored.CredentialFields) != len(seedAlibaba.CredentialFields) {
		t.Errorf("restored credential fields = %+v, want %+v",
			restored.CredentialFields, seedAlibaba.CredentialFields)
	}

	// Custom providers have no initial data to restore.
	if _, err := s.CreateProvider(ProviderInput{ID: "custom-x", Name: "自定义"}); err != nil {
		t.Fatalf("create custom: %v", err)
	}
	if _, err := s.RestoreProvider("custom-x"); !errors.Is(err, ErrProviderNotBuiltin) {
		t.Errorf("restore custom err = %v, want %v", err, ErrProviderNotBuiltin)
	}
	if _, err := s.RestoreProvider("missing"); !errors.Is(err, ErrProviderNotFound) {
		t.Errorf("restore missing err = %v, want %v", err, ErrProviderNotFound)
	}
}

func mustProviders(t *testing.T, s *Store) []providers.Provider {
	t.Helper()
	list, err := s.Providers()
	if err != nil {
		t.Fatalf("Providers: %v", err)
	}
	return list
}

func findSeedProvider(t *testing.T, id string) providers.Provider {
	t.Helper()
	for _, provider := range seedProvidersFromJSON(t) {
		if provider.ID == id {
			return provider
		}
	}
	t.Fatalf("seed provider %q not found", id)
	return providers.Provider{}
}
