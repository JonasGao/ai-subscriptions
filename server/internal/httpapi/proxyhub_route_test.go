package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"ai-subscriptions/internal/store"
)

// TestProxyHubQueryRoutes closes the end-to-end wiring for the ProxyHub
// provider: a recurring subscription dispatches to the usage handler and a
// one-time subscription to the balance handler, both against the cc-usage
// endpoint with the stored apiKey decrypted into a Bearer header.
const proxyhubProbeBody = `{"success":true,"data":[{"extra":"重置 12-16 17:42","isValid":true,"planName":"Max · 今日消耗","unit":"$","used":3.5492555243},{"extra":"重置 12-21 17:42","isValid":true,"planName":"Max · 本週消耗","unit":"$","used":20.664362452},{"extra":"重置 01-13 17:42","isValid":true,"planName":"Max · 月額度","remaining":493.135637548,"total":513.8,"unit":"$","used":20.664362452}]}`

func TestProxyHubQueryRoutes(t *testing.T) {
	t.Run("recurring subscription queries usage", func(t *testing.T) {
		f := newSubscriptionQueryFixture(t, proxyhubProbeBody)
		id := seedOneTimeSubscription(t, f, store.SubscriptionInput{
			Provider:         "proxyhub",
			SubscriptionType: "recurring",
			BillingCycle:     "monthly",
			Credentials:      f.encrypt(t, map[string]string{"apiKey": "sk-proxyhub"}),
		})

		rec := request(t, f.srv, http.MethodGet, "/api/subscriptions/"+id+"/usage", "", f.cookie)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", rec.Code, rec.Body.String())
		}

		var payload map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if payload["provider"] != "proxyhub" {
			t.Errorf("provider = %v, want proxyhub", payload["provider"])
		}
		monthly, ok := payload["monthly"].(map[string]any)
		if !ok {
			t.Fatalf("monthly = %v, want a window", payload["monthly"])
		}
		if monthly["limit"] != "513.80" || monthly["used"] != "20.66" || monthly["remaining"] != "493.14" {
			t.Errorf("monthly = %v, want limit 513.80 used 20.66 remaining 493.14", monthly)
		}
		warnings, _ := payload["warnings"].([]any)
		if len(warnings) != 3 {
			t.Errorf("warnings = %v, want 3额度 metadata lines", payload["warnings"])
		}

		if len(f.client.requests) != 1 {
			t.Fatalf("outbound requests = %d, want 1", len(f.client.requests))
		}
		req := f.client.requests[0]
		if got := req.URL.String(); got != "https://api-proxyhub.jzzcg.com/proxyhub/cc-usage?platform=openai" {
			t.Errorf("url = %q, want ProxyHub cc-usage?platform=openai", got)
		}
		if got := req.Header.Get("Authorization"); got != "Bearer sk-proxyhub" {
			t.Errorf("Authorization = %q, want Bearer sk-proxyhub", got)
		}
	})

	t.Run("one-time subscription queries balance", func(t *testing.T) {
		f := newSubscriptionQueryFixture(t, proxyhubProbeBody)
		id := seedOneTimeSubscription(t, f, store.SubscriptionInput{
			Provider:         "proxyhub",
			SubscriptionType: "one-time",
			Credentials:      f.encrypt(t, map[string]string{"apiKey": "sk-proxyhub"}),
		})

		rec := request(t, f.srv, http.MethodGet, "/api/subscriptions/"+id+"/balance", "", f.cookie)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", rec.Code, rec.Body.String())
		}

		var payload struct {
			Provider     string `json:"provider"`
			IsAvailable  bool   `json:"isAvailable"`
			BalanceInfos []struct {
				Currency  string  `json:"currency"`
				Available string  `json:"available"`
				Total     *string `json:"total"`
				Used      *string `json:"used"`
			} `json:"balanceInfos"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if payload.Provider != "proxyhub" || !payload.IsAvailable {
			t.Errorf("provider/available = %q/%v, want proxyhub/true", payload.Provider, payload.IsAvailable)
		}
		if len(payload.BalanceInfos) != 1 {
			t.Fatalf("balanceInfos = %d, want 1", len(payload.BalanceInfos))
		}
		info := payload.BalanceInfos[0]
		if info.Currency != "$" || info.Available != "493.14" {
			t.Errorf("info = (%q, %q), want ($, 493.14)", info.Currency, info.Available)
		}
		if info.Total == nil || *info.Total != "513.80" {
			t.Errorf("total = %v, want 513.80", info.Total)
		}
		if info.Used == nil || *info.Used != "20.66" {
			t.Errorf("used = %v, want 20.66", info.Used)
		}
	})

	t.Run("test-connection dispatches to the ProxyHub usage handler", func(t *testing.T) {
		f := newSubscriptionQueryFixture(t, proxyhubProbeBody)
		rec := request(t, f.srv, http.MethodPost, "/api/test-connection",
			`{"provider":"proxyhub","credentials":{"apiKey":"sk-proxyhub"}}`, f.cookie)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", rec.Code, rec.Body.String())
		}
		var result struct {
			OK      bool   `json:"ok"`
			Message string `json:"message"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if !result.OK {
			t.Errorf("ok = false, message = %q", result.Message)
		}
	})

	t.Run("panel error propagates as a 502 with the decoded message", func(t *testing.T) {
		f := newSubscriptionQueryFixture(t, "")
		f.client.statusCode = http.StatusUnauthorized
		f.client.body = `{"success":false,"message":"无效的 API 密钥","code":"INVALID_API_KEY"}`
		id := seedOneTimeSubscription(t, f, store.SubscriptionInput{
			Provider:         "proxyhub",
			SubscriptionType: "recurring",
			BillingCycle:     "monthly",
			Credentials:      f.encrypt(t, map[string]string{"apiKey": "dead-key"}),
		})

		rec := request(t, f.srv, http.MethodGet, "/api/subscriptions/"+id+"/usage", "", f.cookie)
		if rec.Code != http.StatusBadGateway {
			t.Fatalf("status = %d, want 502 (body %s)", rec.Code, rec.Body.String())
		}
		if body := rec.Body.String(); !strings.Contains(body, "无效的 API 密钥") || !strings.Contains(body, "INVALID_API_KEY") {
			t.Errorf("body = %q, want decoded panel message and code", body)
		}
	})
}
