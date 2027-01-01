package providers

import (
	"testing"
)

// Script adapter runtime defaults and resolver plumbing (#54). The runtime
// itself lives in internal/script; these tests pin the provider-side contract
// it attaches to: default limits and the subscription identity handed to the
// script adapter.

func TestProviderScriptLimitDefaults(t *testing.T) {
	cases := []struct {
		name                           string
		provider                       Provider
		wantTimeoutSeconds, wantMemory int
	}{
		{"defaults", Provider{ID: "relay"}, DefaultScriptTimeoutSeconds, DefaultScriptMemoryMiB},
		{"custom values", Provider{ID: "relay", ScriptTimeoutSeconds: 12, ScriptMemoryMiB: 96}, 12, 96},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.provider.EffectiveScriptTimeoutSeconds(); got != tc.wantTimeoutSeconds {
				t.Errorf("timeout = %d, want %d", got, tc.wantTimeoutSeconds)
			}
			if got := tc.provider.EffectiveScriptMemoryMiB(); got != tc.wantMemory {
				t.Errorf("memory = %d, want %d", got, tc.wantMemory)
			}
		})
	}
}

type fakeScriptAdapter struct {
	gotSubscription ScriptSubscription
	gotProvider     Provider
}

func (f *fakeScriptAdapter) UsageHandler(provider Provider, subscription ScriptSubscription) (UsageHandler, bool) {
	f.gotProvider = provider
	f.gotSubscription = subscription
	return nil, false
}

func (f *fakeScriptAdapter) BalanceHandler(provider Provider, subscription ScriptSubscription) (BalanceHandler, bool) {
	f.gotProvider = provider
	f.gotSubscription = subscription
	return nil, false
}

func TestResolveScriptAdapterReceivesSubscriptionIdentity(t *testing.T) {
	fake := &fakeScriptAdapter{}
	resolver := NewAdapterResolver().WithScriptAdapter(fake)
	provider := Provider{
		ID:     "relay",
		Script: "function(){}",
		Capabilities: Capabilities{
			Usage:   CapabilityDeclaration{Supported: true, Adapter: AdapterScript},
			Balance: CapabilityDeclaration{Supported: true, Adapter: AdapterScript},
		},
	}
	target := ScriptSubscription{
		ID: "sub-1", Name: "我的订阅", Provider: "relay", ProviderCustom: "",
		SubscriptionType: "recurring", PlanID: "pro",
	}
	resolver.Resolve(provider, "pro", CapabilityUsage, target)
	if fake.gotProvider.ID != "relay" {
		t.Errorf("provider = %q, want relay", fake.gotProvider.ID)
	}
	if fake.gotSubscription != target {
		t.Errorf("usage subscription = %+v, want %+v", fake.gotSubscription, target)
	}

	balanceTarget := target
	balanceTarget.SubscriptionType = "one-time"
	resolver.Resolve(provider, "pro", CapabilityBalance, balanceTarget)
	if fake.gotSubscription != balanceTarget {
		t.Errorf("balance subscription = %+v, want %+v", fake.gotSubscription, balanceTarget)
	}

	// A missing subscription identity falls back to provider id and planID.
	resolver.Resolve(provider, "pro", CapabilityUsage, ScriptSubscription{})
	if fake.gotSubscription.Provider != "relay" || fake.gotSubscription.PlanID != "pro" {
		t.Errorf("fallback subscription = %+v, want provider relay plan pro", fake.gotSubscription)
	}
}

func TestScriptCapabilityFlagsAvailableAfterRuntimeLands(t *testing.T) {
	provider := Provider{
		ID:     "relay",
		Script: "function(){}",
		Capabilities: Capabilities{
			Usage:   CapabilityDeclaration{Supported: true, Adapter: AdapterScript},
			Balance: CapabilityDeclaration{Supported: true, Adapter: AdapterScript},
		},
	}
	if !SupportsUsageQuery(provider) {
		t.Error("SupportsUsageQuery(script) = false, want true")
	}
	if !SupportsBalanceQuery(provider) {
		t.Error("SupportsBalanceQuery(script) = false, want true")
	}
}
