package calibration

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"ai-subscriptions/internal/crypto"
	"ai-subscriptions/internal/model"
	"ai-subscriptions/internal/providers"
	"ai-subscriptions/internal/script"
	"ai-subscriptions/internal/store"
)

func TestAlignResetTimesRunsScriptAdapter(t *testing.T) {
	var hits atomic.Int32
	var authorization atomic.Value
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/usage" {
			http.NotFound(w, r)
			return
		}
		hits.Add(1)
		authorization.Store(r.Header.Get("Authorization"))
		_, _ = w.Write([]byte(`{"limit":100,"used":10,"resetTime":"2024-07-15T12:00:00Z"}`))
	}))
	t.Cleanup(site.Close)

	data := openAlignStore(t)
	cipher := crypto.New("test-secret")
	if _, err := data.CreateProvider(store.ProviderInput{
		ID:   "relay",
		Name: "Relay",
		Script: `(http, kind, subscription, provider) => {
			const response = http.request({
				url: provider.config.baseUrl + "/usage",
				headers: { authorization: "Bearer " + subscription.credentials.token },
			});
			const data = JSON.parse(response.body);
			return {
				fiveHour: null,
				weekly: null,
				monthly: {
					limit: data.limit,
					used: data.used,
					remaining: data.limit - data.used,
					resetTime: data.resetTime,
				},
			};
		}`,
		Config: map[string]string{"baseUrl": site.URL},
		Capabilities: &providers.Capabilities{
			Usage: providers.CapabilityDeclaration{Supported: true, Adapter: providers.AdapterScript},
		},
	}); err != nil {
		t.Fatalf("CreateProvider: %v", err)
	}
	encrypted, err := cipher.EncryptCredentials(map[string]string{"token": "script-token"})
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	seedSubscriptions(t, data, subscription(func(sub *model.Subscription) {
		sub.Provider = "relay"
		sub.PlanID = ""
		sub.Credentials = encrypted
	}))

	service := New(data, cipher, nil, script.New())
	if err := service.AlignResetTimes(context.Background(), triggers("sub-1")); err != nil {
		t.Fatalf("AlignResetTimes: %v", err)
	}
	saved := mustSubscription(t, data, "sub-1")
	if saved.ResetSchedules[0].NextResetTime != "2024-07-15T12:00:00Z" {
		t.Errorf("nextResetTime = %q, want script value", saved.ResetSchedules[0].NextResetTime)
	}
	if hits.Load() != 1 {
		t.Errorf("site hits = %d, want 1", hits.Load())
	}
	if got, _ := authorization.Load().(string); got != "Bearer script-token" {
		t.Errorf("authorization = %q, want Bearer script-token", got)
	}

	// A failing script is skipped like any failed provider fetch.
	broken, err := data.CreateProvider(store.ProviderInput{
		ID: "broken", Name: "Broken",
		Script: `() => { throw new Error("boom"); }`,
		Capabilities: &providers.Capabilities{
			Usage: providers.CapabilityDeclaration{Supported: true, Adapter: providers.AdapterScript},
		},
	})
	if err != nil {
		t.Fatalf("CreateProvider broken: %v", err)
	}
	_ = broken
	seedSubscriptions(t, data, subscription(func(sub *model.Subscription) {
		sub.ID = "sub-2"
		sub.Provider = "broken"
		sub.PlanID = ""
		sub.Credentials = encrypted
		sub.ResetSchedules = []model.ResetSchedule{schedule(func(s *model.ResetSchedule) { s.ID = "sched-2" })}
	}))
	if err := service.AlignResetTimes(context.Background(), triggers("sub-2")); err != nil {
		t.Fatalf("AlignResetTimes broken: %v", err)
	}
	unchanged := mustSubscription(t, data, "sub-2")
	if unchanged.ResetSchedules[0].NextResetTime != "2024-01-01T00:00:00Z" {
		t.Errorf("broken script changed nextResetTime to %q", unchanged.ResetSchedules[0].NextResetTime)
	}
}
