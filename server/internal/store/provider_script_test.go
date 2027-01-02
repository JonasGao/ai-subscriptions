package store

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"ai-subscriptions/internal/providers"
)

const validScript = `(http, kind, subscription, provider) => ({ fiveHour: { limit: "1", used: "0", remaining: "1", resetTime: null }, weekly: null, monthly: null })`

func TestCreateAndUpdateProviderScriptFields(t *testing.T) {
	s := openTestStore(t)
	created, err := s.CreateProvider(ProviderInput{
		ID:                   "relay",
		Name:                 "我的中转",
		Script:               validScript,
		Config:               map[string]string{"baseUrl": "https://relay.example.com", "region": "cn"},
		ScriptTimeoutSeconds: 15,
		ScriptMemoryMiB:      32,
		CredentialFields:     []providers.CredentialField{{Key: "token", Label: "Token", Type: "password", Required: true}},
		Capabilities: &providers.Capabilities{
			Usage:   providers.CapabilityDeclaration{Supported: true, Adapter: providers.AdapterScript},
			Balance: providers.CapabilityDeclaration{Supported: true, Adapter: providers.AdapterScript},
		},
	})
	if err != nil {
		t.Fatalf("CreateProvider: %v", err)
	}
	if created.Script != validScript {
		t.Errorf("script = %q", created.Script)
	}
	if !reflect.DeepEqual(created.Config, map[string]string{"baseUrl": "https://relay.example.com", "region": "cn"}) {
		t.Errorf("config = %#v", created.Config)
	}
	if created.ScriptTimeoutSeconds != 15 || created.ScriptMemoryMiB != 32 {
		t.Errorf("limits = %d/%d, want 15/32", created.ScriptTimeoutSeconds, created.ScriptMemoryMiB)
	}
	if created.ScriptTimeoutSeconds != 15 || created.ScriptMemoryMiB != 32 {
		t.Errorf("returned limits = %d/%d", created.ScriptTimeoutSeconds, created.ScriptMemoryMiB)
	}

	reloaded, ok := s.ProviderByID("relay")
	if !ok {
		t.Fatal("relay missing after reload")
	}
	if reloaded.Script != validScript || !reflect.DeepEqual(reloaded.Config, created.Config) ||
		reloaded.ScriptTimeoutSeconds != 15 || reloaded.ScriptMemoryMiB != 32 {
		t.Errorf("reloaded = %+v", reloaded)
	}
	listed, err := s.Providers()
	if err != nil {
		t.Fatalf("Providers: %v", err)
	}
	found := false
	for _, provider := range listed {
		if provider.ID == "relay" {
			found = true
			if provider.Script != validScript || !reflect.DeepEqual(provider.Config, created.Config) {
				t.Errorf("listed relay = %+v", provider)
			}
		}
	}
	if !found {
		t.Fatal("relay missing from Providers()")
	}

	newScript := `(http, kind, subscription, provider) => ({ weekly: { limit: "2", used: "1", remaining: "1", resetTime: null }, fiveHour: null, monthly: null })`
	newConfig := map[string]string{"baseUrl": "https://new.example.com"}
	newTimeout, newMemory := 45, 48
	updated, err := s.UpdateProvider("relay", ProviderUpdates{
		Script:               &newScript,
		Config:               &newConfig,
		ScriptTimeoutSeconds: &newTimeout,
		ScriptMemoryMiB:      &newMemory,
	})
	if err != nil {
		t.Fatalf("UpdateProvider: %v", err)
	}
	if updated.Script != newScript || !reflect.DeepEqual(updated.Config, newConfig) ||
		updated.ScriptTimeoutSeconds != 45 || updated.ScriptMemoryMiB != 48 {
		t.Errorf("updated = %+v", updated)
	}

	// Clearing the script and resetting limits to 0 (use defaults) works.
	empty := ""
	zero := 0
	emptyConfig := map[string]string{}
	cleared, err := s.UpdateProvider("relay", ProviderUpdates{
		Script: &empty, Config: &emptyConfig, ScriptTimeoutSeconds: &zero, ScriptMemoryMiB: &zero,
	})
	if err != nil {
		t.Fatalf("clear script: %v", err)
	}
	if cleared.Script != "" || len(cleared.Config) != 0 || cleared.ScriptTimeoutSeconds != 0 || cleared.ScriptMemoryMiB != 0 {
		t.Errorf("cleared = %+v", cleared)
	}
}

func TestProviderScriptValidation(t *testing.T) {
	s := openTestStore(t)
	tooLong := strings.Repeat("a", providers.MaxScriptBytes+1)

	createCases := []struct {
		name    string
		input   ProviderInput
		wantErr error
	}{
		{"valid syntax that throws is not executed on save", ProviderInput{ID: "p-throw", Name: "Throw", Script: `throw new Error("must not run at save");`}, nil},
		{"syntax error", ProviderInput{ID: "p-syntax", Name: "Syntax", Script: `(http) => {`}, ErrProviderScriptInvalid},
		{"bare function expression is a syntax error", ProviderInput{ID: "p-bare", Name: "Bare", Script: `function (http) { return {}; }`}, ErrProviderScriptInvalid},
		{"script too long", ProviderInput{ID: "p-long", Name: "Long", Script: tooLong}, ErrProviderScriptTooLong},
		{"negative timeout", ProviderInput{ID: "p-t1", Name: "T1", ScriptTimeoutSeconds: -1}, ErrProviderScriptTimeoutInvalid},
		{"timeout over max", ProviderInput{ID: "p-t2", Name: "T2", ScriptTimeoutSeconds: providers.MaxScriptTimeoutSeconds + 1}, ErrProviderScriptTimeoutInvalid},
		{"memory under min", ProviderInput{ID: "p-m1", Name: "M1", ScriptMemoryMiB: providers.MinScriptMemoryMiB - 1}, ErrProviderScriptMemoryInvalid},
		{"memory over max", ProviderInput{ID: "p-m2", Name: "M2", ScriptMemoryMiB: providers.MaxScriptMemoryMiB + 1}, ErrProviderScriptMemoryInvalid},
		{"config empty key", ProviderInput{ID: "p-c1", Name: "C1", Config: map[string]string{" ": "x"}}, ErrProviderConfigInvalid},
		{"config duplicate after trim", ProviderInput{ID: "p-c2", Name: "C2", Config: map[string]string{" a": "1", "a": "2"}}, ErrProviderConfigInvalid},
		{"valid boundary limits", ProviderInput{ID: "p-ok", Name: "OK", ScriptTimeoutSeconds: providers.MinScriptTimeoutSeconds, ScriptMemoryMiB: providers.MaxScriptMemoryMiB}, nil},
	}
	for _, tc := range createCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := s.CreateProvider(tc.input)
			if tc.wantErr == nil {
				if err != nil {
					t.Fatalf("CreateProvider error = %v, want nil", err)
				}
				return
			}
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("CreateProvider error = %v, want %v", err, tc.wantErr)
			}
		})
	}

	if _, err := s.CreateProvider(ProviderInput{ID: "relay", Name: "Relay"}); err != nil {
		t.Fatalf("seed relay: %v", err)
	}
	badScript := `(http) => {`
	badTimeout := providers.MaxScriptTimeoutSeconds + 1
	badMemory := providers.MinScriptMemoryMiB - 1
	badConfig := map[string]string{"": "x"}
	for _, tc := range []struct {
		name    string
		updates ProviderUpdates
		wantErr error
	}{
		{"update syntax error", ProviderUpdates{Script: &badScript}, ErrProviderScriptInvalid},
		{"update timeout", ProviderUpdates{ScriptTimeoutSeconds: &badTimeout}, ErrProviderScriptTimeoutInvalid},
		{"update memory", ProviderUpdates{ScriptMemoryMiB: &badMemory}, ErrProviderScriptMemoryInvalid},
		{"update config", ProviderUpdates{Config: &badConfig}, ErrProviderConfigInvalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := s.UpdateProvider("relay", tc.updates)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("UpdateProvider error = %v, want %v", err, tc.wantErr)
			}
		})
	}
}

func TestBuiltinProviderRejectsScriptFieldWrites(t *testing.T) {
	s := openTestStore(t)
	script := validScript
	config := map[string]string{"baseUrl": "https://x.example.com"}
	timeout, memory := 10, 32
	for _, tc := range []struct {
		name    string
		updates ProviderUpdates
	}{
		{"script", ProviderUpdates{Script: &script}},
		{"config", ProviderUpdates{Config: &config}},
		{"timeout", ProviderUpdates{ScriptTimeoutSeconds: &timeout}},
		{"memory", ProviderUpdates{ScriptMemoryMiB: &memory}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := s.UpdateProvider("openai", tc.updates)
			if !errors.Is(err, ErrProviderDeclarationsReadOnly) {
				t.Fatalf("UpdateProvider error = %v, want ErrProviderDeclarationsReadOnly", err)
			}
		})
	}
}

func TestRestoreProviderResetsScriptFields(t *testing.T) {
	s := openTestStore(t)
	script := validScript
	if _, err := s.db.Exec(`
		UPDATE providers
		SET script = ?, config = ?, script_timeout_seconds = 10, script_memory_mib = 32
		WHERE id = ?`,
		script, `{"baseUrl":"https://x.example.com"}`, "openai"); err != nil {
		t.Fatalf("seed builtin script fields: %v", err)
	}
	before, ok := s.ProviderByID("openai")
	if !ok || before.Script != script || len(before.Config) != 1 ||
		before.ScriptTimeoutSeconds != 10 || before.ScriptMemoryMiB != 32 {
		t.Fatalf("seeded builtin = %+v ok=%v", before, ok)
	}
	restored, err := s.RestoreProvider("openai")
	if err != nil {
		t.Fatalf("RestoreProvider: %v", err)
	}
	if restored.Script != "" || len(restored.Config) != 0 || restored.ScriptTimeoutSeconds != 0 || restored.ScriptMemoryMiB != 0 {
		t.Errorf("restored fields = %+v", restored)
	}
}
