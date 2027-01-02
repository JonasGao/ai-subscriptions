package calibration

import (
	"context"
	"testing"

	"ai-subscriptions/internal/crypto"
	"ai-subscriptions/internal/model"
	"ai-subscriptions/internal/providers"
)

type stubProviderCatalog struct {
	provider providers.Provider
	ok       bool
}

func (c stubProviderCatalog) ProviderByID(id string) (providers.Provider, bool) {
	if c.ok && id == c.provider.ID {
		return c.provider, true
	}
	return providers.Provider{}, false
}

func TestAlignResetTimesReadsDatabaseProviderRecords(t *testing.T) {
	data := openAlignStore(t)
	seedSubscriptions(t, data, subscription(func(sub *model.Subscription) {
		sub.Provider = "moonshot"
		sub.PlanID = "kimi-code"
		cipher := crypto.New("test-secret")
		encrypted, err := cipher.EncryptCredentials(map[string]string{"apiKey": "k"})
		if err != nil {
			t.Fatalf("encrypt: %v", err)
		}
		sub.Credentials = encrypted
	}))
	if _, err := data.DB().Exec(
		`UPDATE provider_plans SET usage_supported = 0, usage_adapter = '' WHERE provider_id = 'moonshot' AND id = 'kimi-code'`,
	); err != nil {
		t.Fatalf("disable usage declaration: %v", err)
	}
	client := &stubHTTP{body: moonshotUsageBody}
	service := New(data, crypto.New("test-secret"), client)

	if err := service.AlignResetTimes(context.Background(), triggers("sub-1")); err != nil {
		t.Fatalf("AlignResetTimes: %v", err)
	}
	if client.requests != 0 {
		t.Fatalf("outbound requests = %d, want 0 after database declaration removal", client.requests)
	}
	assertUnchanged(t, data)
}

func TestAlignResetTimesConsultsInjectedProviderCatalog(t *testing.T) {
	data := openAlignStore(t)
	seedSubscriptions(t, data, subscription(func(sub *model.Subscription) {
		sub.Provider = "moonshot"
		sub.PlanID = "kimi-code"
		cipher := crypto.New("test-secret")
		encrypted, err := cipher.EncryptCredentials(map[string]string{"apiKey": "k"})
		if err != nil {
			t.Fatalf("encrypt: %v", err)
		}
		sub.Credentials = encrypted
	}))
	client := &stubHTTP{body: moonshotUsageBody}
	service := New(data, crypto.New("test-secret"), client)
	// The database has a valid moonshot usage declaration; the injected
	// catalogue reports a provider with no declarations, so a skipped fetch
	// proves calibration reads providers through the injected seam.
	service.Catalog = stubProviderCatalog{
		provider: providers.Provider{ID: "moonshot", Name: "No URL"},
		ok:       true,
	}

	if err := service.AlignResetTimes(context.Background(), triggers("sub-1")); err != nil {
		t.Fatalf("AlignResetTimes: %v", err)
	}
	if client.requests != 0 {
		t.Fatalf("outbound requests = %d, want 0 from injected catalogue", client.requests)
	}
	assertUnchanged(t, data)
}
