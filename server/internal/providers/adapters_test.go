package providers

import (
	"testing"
)

// Table-driven coverage for the adapter resolution entry (#53): built-in
// adapters registered by name, plan capability overrides, declaration-driven
// models resolution and custom providers bound to the OpenAI-compatible URL.

func TestBuiltinSubscriptionTypeDeclarations(t *testing.T) {
	for _, provider := range builtinSeedProviders(t) {
		for _, subscriptionType := range []string{"recurring", "one-time"} {
			if !ProviderSupportsSubscriptionType(provider, subscriptionType) {
				t.Errorf("built-in provider %q does not declare %q", provider.ID, subscriptionType)
			}
		}
	}
}

func TestAdapterResolutionEntry(t *testing.T) {
	resolver := NewAdapterResolver()
	providerWith := func(provider Provider) Provider { return provider }

	usageCases := []struct {
		name     string
		provider Provider
		planID   string
		wantOK   bool
		wantType any
	}{
		{"moonshot kimi-code usage", findProvider(t, "moonshot"), "kimi-code", true, (*moonshotUsageHandler)(nil)},
		{"moonshot without plan uses provider declaration", findProvider(t, "moonshot"), "", true, (*moonshotUsageHandler)(nil)},
		{"alibaba token-plan usage", findProvider(t, "alibaba"), "token-plan", true, (*tokenPlanUsageHandler)(nil)},
		{"alibaba coding-plan usage disabled by plan override", findProvider(t, "alibaba"), "coding-plan", false, nil},
		{"opencode go usage", findProvider(t, "opencode"), "go", true, (*opencodeUsageHandler)(nil)},
		{"opencode zen usage disabled by plan override", findProvider(t, "opencode"), "zen", false, nil},
		{"github usage", findProvider(t, "github"), "", true, (*githubUsageHandler)(nil)},
		{"deepseek has no usage", findProvider(t, "deepseek"), "", false, nil},
		{"custom provider bound to built-in adapter name", Provider{ID: "relay", Capabilities: Capabilities{Usage: CapabilityDeclaration{Supported: true, Adapter: "dddai"}}}, "", true, (*dddaiUsageHandler)(nil)},
		{"custom provider bound to its script before #54", Provider{ID: "relay", Capabilities: Capabilities{Usage: CapabilityDeclaration{Supported: true, Adapter: AdapterScript}}}, "", false, nil},
		{"unknown adapter", Provider{ID: "relay", Capabilities: Capabilities{Usage: CapabilityDeclaration{Supported: true, Adapter: "missing"}}}, "", false, nil},
	}
	for _, tc := range usageCases {
		t.Run("usage/"+tc.name, func(t *testing.T) {
			resolved, ok := resolver.Resolve(providerWith(tc.provider), tc.planID, CapabilityUsage, ScriptSubscription{})
			if ok != tc.wantOK {
				t.Fatalf("ok = %v, want %v", ok, tc.wantOK)
			}
			if !ok {
				return
			}
			if resolved.Usage == nil {
				t.Fatal("resolved usage handler = nil")
			}
			if tc.wantType != nil {
				switch tc.wantType.(type) {
				case *moonshotUsageHandler:
					if _, ok := resolved.Usage.(*moonshotUsageHandler); !ok {
						t.Errorf("handler = %T, want *moonshotUsageHandler", resolved.Usage)
					}
				case *tokenPlanUsageHandler:
					if _, ok := resolved.Usage.(*tokenPlanUsageHandler); !ok {
						t.Errorf("handler = %T, want *tokenPlanUsageHandler", resolved.Usage)
					}
				case *opencodeUsageHandler:
					if _, ok := resolved.Usage.(*opencodeUsageHandler); !ok {
						t.Errorf("handler = %T, want *opencodeUsageHandler", resolved.Usage)
					}
				case *githubUsageHandler:
					if _, ok := resolved.Usage.(*githubUsageHandler); !ok {
						t.Errorf("handler = %T, want *githubUsageHandler", resolved.Usage)
					}
				case *dddaiUsageHandler:
					if _, ok := resolved.Usage.(*dddaiUsageHandler); !ok {
						t.Errorf("handler = %T, want *dddaiUsageHandler", resolved.Usage)
					}
				}
			}
		})
	}

	balanceCases := []struct {
		name     string
		provider Provider
		planID   string
		wantOK   bool
	}{
		{"moonshot balance", findProvider(t, "moonshot"), "", true},
		{"deepseek balance", findProvider(t, "deepseek"), "", true},
		{"fangzhou has no balance", findProvider(t, "fangzhou"), "codingplan", false},
		{"alibaba has no balance", findProvider(t, "alibaba"), "token-plan", false},
		{"custom script balance before #54", Provider{ID: "relay", Capabilities: Capabilities{Balance: CapabilityDeclaration{Supported: true, Adapter: AdapterScript}}}, "", false},
	}
	for _, tc := range balanceCases {
		t.Run("balance/"+tc.name, func(t *testing.T) {
			resolved, ok := resolver.Resolve(tc.provider, tc.planID, CapabilityBalance, ScriptSubscription{})
			if ok != tc.wantOK {
				t.Fatalf("ok = %v, want %v", ok, tc.wantOK)
			}
			if ok && resolved.Balance == nil {
				t.Error("resolved balance handler = nil")
			}
		})
	}

	modelsCases := []struct {
		name     string
		provider Provider
		planID   string
		wantOK   bool
		wantURL  string
		wantKind string // "generic", "github", "fangzhou-plan", "fangzhou"
	}{
		{"deepseek generic", findProvider(t, "deepseek"), "", true, "https://api.deepseek.com/models", "generic"},
		{"moonshot plan endpoint", findProvider(t, "moonshot"), "kimi-code", true, "https://api.kimi.com/coding/v1/models", "generic"},
		{"zhipu coding-plan endpoint", findProvider(t, "zhipu"), "coding-plan", true, "https://open.bigmodel.cn/api/coding/paas/v4/models", "generic"},
		{"zhipu without matching plan has no URL", findProvider(t, "zhipu"), "nonexistent", false, "", ""},
		{"alibaba coding-plan public endpoint", findProvider(t, "alibaba"), "coding-plan", true, "https://coding.dashscope.aliyuncs.com/v1/models", "generic"},
		{"alibaba token-plan endpoint", findProvider(t, "alibaba"), "token-plan", true, "https://token-plan.cn-beijing.maas.aliyuncs.com/compatible-mode/v1/models", "generic"},
		{"alibaba without plan has no provider-level URL", findProvider(t, "alibaba"), "", false, "", ""},
		{"opencode go endpoint", findProvider(t, "opencode"), "go", true, "https://opencode.ai/zen/go/v1/models", "generic"},
		{"opencode zen disabled by plan override", findProvider(t, "opencode"), "zen", false, "", ""},
		{"github exception handler", findProvider(t, "github"), "", true, "https://api.githubcopilot.com/models", "github"},
		{"fangzhou codingplan exception handler", findProvider(t, "fangzhou"), "codingplan", true, "https://open.volcengineapi.com/?Action=ListArkCodeLatestModel&Version=2024-01-01", "fangzhou-plan"},
		{"fangzhou provider-level exception handler", findProvider(t, "fangzhou"), "", true, "https://open.volcengineapi.com/?Action=ListFoundationModels&Version=2024-01-01", "fangzhou"},
		{"custom provider with modelsApiUrl", Provider{ID: "relay", ModelsAPIURL: "https://relay.example.com/v1/models", Capabilities: Capabilities{Models: CapabilityDeclaration{Supported: true, Adapter: AdapterOpenAICompatible}}}, "", true, "https://relay.example.com/v1/models", "generic"},
		{"modelsApiUrl alone is not a declaration", Provider{ID: "relay", ModelsAPIURL: "https://relay.example.com/v1/models"}, "", false, "", ""},
	}
	for _, tc := range modelsCases {
		t.Run("models/"+tc.name, func(t *testing.T) {
			resolved, ok := resolver.Resolve(tc.provider, tc.planID, CapabilityModels, ScriptSubscription{})
			if ok != tc.wantOK {
				t.Fatalf("ok = %v, want %v", ok, tc.wantOK)
			}
			if !ok {
				return
			}
			if resolved.ModelsAPIURL != tc.wantURL {
				t.Errorf("url = %q, want %q", resolved.ModelsAPIURL, tc.wantURL)
			}
			switch tc.wantKind {
			case "generic":
				if _, isGeneric := resolved.Models.(genericModelsHandler); !isGeneric {
					t.Errorf("handler = %T, want genericModelsHandler", resolved.Models)
				}
			case "github":
				if _, isGithub := resolved.Models.(githubModelsHandler); !isGithub {
					t.Errorf("handler = %T, want githubModelsHandler", resolved.Models)
				}
			case "fangzhou-plan":
				if _, isPlan := resolved.Models.(codingPlanModelsHandler); !isPlan {
					t.Errorf("handler = %T, want codingPlanModelsHandler", resolved.Models)
				}
			case "fangzhou":
				if _, isFangzhou := resolved.Models.(fangzhouModelsHandler); !isFangzhou {
					t.Errorf("handler = %T, want fangzhouModelsHandler", resolved.Models)
				}
			}
		})
	}
}

// TestCapabilityFlagsMatchResolver pins "supports* 由声明得出，并且与实际可用的
// 查询一致" across every built-in provider and plan: the provider-level flag
// must be true exactly when at least one plan (or the provider itself) resolves
// an adapter for that capability.
func TestCapabilityFlagsMatchResolver(t *testing.T) {
	resolver := NewAdapterResolver()
	resolvesAny := func(provider Provider, kind CapabilityKind) bool {
		if _, ok := resolver.Resolve(provider, "", kind, ScriptSubscription{}); ok {
			return true
		}
		for _, plan := range provider.Plans {
			if _, ok := resolver.Resolve(provider, plan.ID, kind, ScriptSubscription{}); ok {
				return true
			}
		}
		return false
	}
	for _, provider := range builtinSeedProviders(t) {
		for _, tc := range []struct {
			kind CapabilityKind
			flag bool
		}{
			{CapabilityUsage, SupportsUsageQuery(provider)},
			{CapabilityBalance, SupportsBalanceQuery(provider)},
			{CapabilityModels, SupportsModelsQuery(provider)},
		} {
			want := resolvesAny(provider, tc.kind)
			if tc.flag != want {
				t.Errorf("provider %q %s flag = %v, resolver availability = %v", provider.ID, tc.kind, tc.flag, want)
			}
		}
	}
}
