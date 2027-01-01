package providers

import "testing"

// Capability flags are derived from provider declarations and the registered
// adapters (#53, ADR-0020). Subtest names keep the old parity case names where
// the behaviour still maps onto them.

func TestSupportsUsageQuery(t *testing.T) {
	t.Run("deepseek: no usage capability → false", func(t *testing.T) {
		if SupportsUsageQuery(findProvider(t, "deepseek")) {
			t.Error("SupportsUsageQuery(deepseek) = true, want false")
		}
	})
	t.Run("moonshot: declared usage adapter → true", func(t *testing.T) {
		if !SupportsUsageQuery(findProvider(t, "moonshot")) {
			t.Error("SupportsUsageQuery(moonshot) = false, want true")
		}
	})
	t.Run("fangzhou: plan-level usage adapters → true", func(t *testing.T) {
		if !SupportsUsageQuery(findProvider(t, "fangzhou")) {
			t.Error("SupportsUsageQuery(fangzhou) = false, want true")
		}
	})
	t.Run("openai: no declarations → false", func(t *testing.T) {
		if SupportsUsageQuery(findProvider(t, "openai")) {
			t.Error("SupportsUsageQuery(openai) = true, want false")
		}
	})
	t.Run("unknown provider → false", func(t *testing.T) {
		if SupportsUsageQuery(Provider{ID: "nonexistent"}) {
			t.Error("SupportsUsageQuery(nonexistent) = true, want false")
		}
	})
	t.Run("declared adapter that is not registered → false", func(t *testing.T) {
		provider := Provider{
			ID: "synthetic",
			Capabilities: Capabilities{
				Usage: CapabilityDeclaration{Supported: true, Adapter: "missing-adapter"},
			},
		}
		if SupportsUsageQuery(provider) {
			t.Error("SupportsUsageQuery with unregistered adapter = true, want false")
		}
	})
	t.Run("script declaration without a script runtime → false", func(t *testing.T) {
		provider := Provider{
			ID: "scripted",
			Capabilities: Capabilities{
				Usage: CapabilityDeclaration{Supported: true, Adapter: AdapterScript},
			},
		}
		if SupportsUsageQuery(provider) {
			t.Error("SupportsUsageQuery(script) = true, want false before #54 wires the runtime")
		}
	})
}

func TestSupportsBalanceQuery(t *testing.T) {
	t.Run("deepseek: declared balance adapter → true", func(t *testing.T) {
		if !SupportsBalanceQuery(findProvider(t, "deepseek")) {
			t.Error("SupportsBalanceQuery(deepseek) = false, want true")
		}
	})
	t.Run("moonshot: declared balance adapter → true", func(t *testing.T) {
		if !SupportsBalanceQuery(findProvider(t, "moonshot")) {
			t.Error("SupportsBalanceQuery(moonshot) = false, want true")
		}
	})
	t.Run("fangzhou: no balance capability → false", func(t *testing.T) {
		if SupportsBalanceQuery(findProvider(t, "fangzhou")) {
			t.Error("SupportsBalanceQuery(fangzhou) = true, want false")
		}
	})
	t.Run("openai: no declarations → false", func(t *testing.T) {
		if SupportsBalanceQuery(findProvider(t, "openai")) {
			t.Error("SupportsBalanceQuery(openai) = true, want false")
		}
	})
}

func TestSupportsModelsQuery(t *testing.T) {
	t.Run("deepseek: declared openai-compatible models capability → true", func(t *testing.T) {
		if !SupportsModelsQuery(findProvider(t, "deepseek")) {
			t.Error("SupportsModelsQuery = false, want true")
		}
	})
	t.Run("moonshot: provider-level + plan-level models URL → true", func(t *testing.T) {
		if !SupportsModelsQuery(findProvider(t, "moonshot")) {
			t.Error("SupportsModelsQuery = false, want true")
		}
	})
	t.Run("zhipu: plan-level models URL only → true", func(t *testing.T) {
		if !SupportsModelsQuery(findProvider(t, "zhipu")) {
			t.Error("SupportsModelsQuery = false, want true")
		}
	})
	t.Run("alibaba: plan-level models URL only → true", func(t *testing.T) {
		if !SupportsModelsQuery(findProvider(t, "alibaba")) {
			t.Error("SupportsModelsQuery = false, want true")
		}
	})
	t.Run("openai: no models declaration → false", func(t *testing.T) {
		if SupportsModelsQuery(findProvider(t, "openai")) {
			t.Error("SupportsModelsQuery = true, want false")
		}
	})
	t.Run("modelsApiUrl without a models declaration is NOT enough", func(t *testing.T) {
		provider := Provider{ID: "url-only", ModelsAPIURL: "https://example.com/models"}
		if SupportsModelsQuery(provider) {
			t.Error("SupportsModelsQuery = true, want false without declaration")
		}
	})
	t.Run("declared models capability with modelsApiUrl → true", func(t *testing.T) {
		provider := Provider{
			ID:           "custom",
			ModelsAPIURL: "https://example.com/models",
			Capabilities: Capabilities{
				Models: CapabilityDeclaration{Supported: true, Adapter: AdapterOpenAICompatible},
			},
		}
		if !SupportsModelsQuery(provider) {
			t.Error("SupportsModelsQuery = false, want true")
		}
	})
	t.Run("declared openai-compatible without any models URL → false", func(t *testing.T) {
		provider := Provider{
			ID: "custom",
			Capabilities: Capabilities{
				Models: CapabilityDeclaration{Supported: true, Adapter: AdapterOpenAICompatible},
			},
		}
		if SupportsModelsQuery(provider) {
			t.Error("SupportsModelsQuery = true, want false without URL")
		}
	})
	t.Run("provider with plans but no models declaration → false", func(t *testing.T) {
		provider := Provider{
			ID: "alibaba",
			Plans: []PlanDefinition{
				{ID: "coding-plan", Name: "Coding Plan", ModelsAPIURL: "https://coding.example/models"},
			},
		}
		if SupportsModelsQuery(provider) {
			t.Error("SupportsModelsQuery = true, want false without declaration")
		}
	})
}

func makeProvider(id string) Provider { return Provider{ID: id, Name: id} }

func sub(provider, providerCustom string) ProviderRef {
	return ProviderRef{Provider: provider, ProviderCustom: providerCustom}
}

func TestEnrichProviders(t *testing.T) {
	t.Run("derives capability flags from declarations and registered adapters", func(t *testing.T) {
		checks := []struct {
			id                     string
			balance, usage, models bool
		}{
			{"deepseek", true, false, true},
			{"moonshot", true, true, true},
			{"fangzhou", false, true, true},
			{"openai", false, false, false},
		}
		providers := make([]Provider, 0, len(checks))
		for _, check := range checks {
			providers = append(providers, findProvider(t, check.id))
		}

		result := EnrichProviders(providers, nil, nil)
		for i, want := range checks {
			got := result[i]
			if got.ID != want.id ||
				got.SupportsBalanceQuery != want.balance ||
				got.SupportsUsageQuery != want.usage ||
				got.SupportsModelsQuery != want.models {
				t.Errorf("result[%d] = {id:%q balance:%v usage:%v models:%v}, want %+v",
					i, got.ID, got.SupportsBalanceQuery, got.SupportsUsageQuery, got.SupportsModelsQuery, want)
			}
		}
	})

	t.Run("counts subscriptions per provider", func(t *testing.T) {
		subs := []ProviderRef{
			sub("deepseek", ""),
			sub("deepseek", ""),
			sub("moonshot", ""),
			sub("other", "Foo"),
		}
		result := EnrichProviders([]Provider{makeProvider("deepseek"), makeProvider("moonshot")}, subs, nil)
		if result[0].SubscriptionCount != 2 {
			t.Errorf("deepseek subscriptionCount = %d, want 2", result[0].SubscriptionCount)
		}
		if result[1].SubscriptionCount != 1 {
			t.Errorf("moonshot subscriptionCount = %d, want 1", result[1].SubscriptionCount)
		}
	})

	t.Run("counts tools per provider", func(t *testing.T) {
		tools := []ProviderRef{
			sub("openai", ""),
			sub("openai", ""),
			sub("openai", ""),
			sub("other", "Bar"),
		}
		result := EnrichProviders([]Provider{makeProvider("openai")}, nil, tools)
		if result[0].ToolCount != 3 {
			t.Errorf("openai toolCount = %d, want 3", result[0].ToolCount)
		}
	})

	t.Run("returns zero counts for providers with no refs", func(t *testing.T) {
		result := EnrichProviders([]Provider{makeProvider("openai")}, nil, nil)
		if result[0].SubscriptionCount != 0 || result[0].ToolCount != 0 {
			t.Errorf("counts = (%d, %d), want (0, 0)", result[0].SubscriptionCount, result[0].ToolCount)
		}
	})
}

func TestUnregisteredProviderNames(t *testing.T) {
	t.Run("groups providerCustom values where provider === 'other'", func(t *testing.T) {
		subs := []ProviderRef{
			sub("other", "FooAPI"),
			sub("other", "FooAPI"),
			sub("other", "BarSvc"),
			sub("deepseek", ""),
		}
		tools := []ProviderRef{
			sub("other", "FooAPI"),
			sub("other", "BarSvc"),
			sub("other", "BarSvc"),
		}

		got := UnregisteredProviderNames(subs, tools)
		want := []UnregisteredProviderName{
			{Name: "BarSvc", Count: 3},
			{Name: "FooAPI", Count: 3},
		}
		assertUnregistered(t, got, want)
	})

	t.Run("sorts by count desc then name asc", func(t *testing.T) {
		subs := []ProviderRef{
			sub("other", "Z"),
			sub("other", "Z"),
			sub("other", "A"),
			sub("other", "A"),
			sub("other", "M"),
			sub("other", "M"),
			sub("other", "Top"),
			sub("other", "Top"),
			sub("other", "Top"),
		}
		got := UnregisteredProviderNames(subs, nil)
		want := []UnregisteredProviderName{
			{Name: "Top", Count: 3},
			{Name: "A", Count: 2},
			{Name: "M", Count: 2},
			{Name: "Z", Count: 2},
		}
		assertUnregistered(t, got, want)
	})

	t.Run("ignores empty / whitespace-only providerCustom", func(t *testing.T) {
		subs := []ProviderRef{
			sub("other", ""),
			sub("other", "   "),
			sub("other", ""),
		}
		if got := UnregisteredProviderNames(subs, nil); len(got) != 0 {
			t.Errorf("got %v, want empty", got)
		}
	})

	t.Run("returns empty when nothing is 'other'", func(t *testing.T) {
		subs := []ProviderRef{sub("deepseek", "")}
		tools := []ProviderRef{sub("openai", "")}
		if got := UnregisteredProviderNames(subs, tools); len(got) != 0 {
			t.Errorf("got %v, want empty", got)
		}
	})
}

func assertUnregistered(t *testing.T, got, want []UnregisteredProviderName) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("[%d] got %v, want %v", i, got[i], want[i])
		}
	}
}

// Supplementary (not one of the 23 parity cases): pins the tie-break order to
// the old stack's name.localeCompare (ICU en-US), which differs from Go byte
// order for mixed case. Expected list was captured from the old stack.
func TestUnregisteredProviderNamesCollation(t *testing.T) {
	subs := []ProviderRef{
		sub("other", "OpenAI"), sub("other", "openai"),
		sub("other", "Anthropic"), sub("other", "anthropic"),
		sub("other", "FooAPI"), sub("other", "bar"),
		sub("other", "Zed"), sub("other", "Alpha"),
		sub("other", "alpha"), sub("other", "ALPHA"),
	}
	got := UnregisteredProviderNames(subs, nil)

	want := []string{"alpha", "Alpha", "ALPHA", "anthropic", "Anthropic", "bar", "FooAPI", "openai", "OpenAI", "Zed"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i].Name != want[i] {
			t.Errorf("[%d] name = %q, want %q (full: %v)", i, got[i].Name, want[i], got)
		}
	}
}
