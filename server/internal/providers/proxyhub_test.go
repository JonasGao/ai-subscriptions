package providers

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

// Live probe of GET https://api-proxyhub.jzzcg.com/proxyhub/cc-usage?platform=openai
// (Max plan): today/week rows carry used only; the monthly row carries the
// total/used/remaining quota.
const proxyHubMaxProbe = `{"success":true,"data":[{"extra":"重置 12-16 17:42","isValid":true,"planName":"Max · 今日消耗","unit":"$","used":3.5492555243},{"extra":"重置 12-21 17:42","isValid":true,"planName":"Max · 本週消耗","unit":"$","used":20.664362452},{"extra":"重置 01-13 17:42","isValid":true,"planName":"Max · 月額度","remaining":493.135637548,"total":513.8,"unit":"$","used":20.664362452}]}`

// The pay-as-you-go shape returned when platform is absent/not openai: a
// remaining-only wallet row plus consumption-only rows.
const proxyHubWalletProbe = `{"success":true,"data":[{"isValid":true,"planName":"按量餘額","remaining":21.26906235,"unit":"$"},{"isValid":true,"planName":"今日消耗","unit":"$","used":0},{"isValid":true,"planName":"本週消耗","unit":"$","used":0},{"isValid":true,"planName":"本月消耗","unit":"$","used":0}]}`

func TestProxyHubUsageHandler(t *testing.T) {
	t.Run("real Max probe payload maps the monthly quota into Monthly", func(t *testing.T) {
		result, err := FetchProxyHubUsage(context.Background(), cannedHTTPDoer{body: proxyHubMaxProbe}, "test-key")
		if err != nil {
			t.Fatalf("FetchProxyHubUsage: %v", err)
		}
		if result.Provider != "proxyhub" {
			t.Errorf("provider = %q, want proxyhub", result.Provider)
		}
		if result.FiveHour != nil || result.Weekly != nil {
			t.Errorf("5h/weekly should be nil: %+v / %+v", result.FiveHour, result.Weekly)
		}
		if result.Monthly == nil {
			t.Fatal("Monthly = nil, want non-nil")
		}
		if result.Monthly.Limit != "513.80" || result.Monthly.Used != "20.66" || result.Monthly.Remaining != "493.14" {
			t.Errorf("Monthly = %+v, want limit 513.80 used 20.66 remaining 493.14", result.Monthly)
		}
		if result.Monthly.ResetTime != nil {
			t.Errorf("Monthly.ResetTime = %q, want nil (extra is not ISO)", *result.Monthly.ResetTime)
		}
		assertStrings(t, result.Warnings, []string{
			"Max · 今日消耗: 3.55 $ · 重置 12-16 17:42",
			"Max · 本週消耗: 20.66 $ · 重置 12-21 17:42",
			"Max · 月額度 · $ · 重置 01-13 17:42",
		})
	})

	t.Run("wallet probe payload maps 按量餘額 into Monthly and lists consumption", func(t *testing.T) {
		result, err := FetchProxyHubUsage(context.Background(), cannedHTTPDoer{body: proxyHubWalletProbe}, "test-key")
		if err != nil {
			t.Fatalf("FetchProxyHubUsage: %v", err)
		}
		if result.Monthly == nil {
			t.Fatal("Monthly = nil, want non-nil")
		}
		if result.Monthly.Limit != "21.27" || result.Monthly.Used != "0.00" || result.Monthly.Remaining != "21.27" {
			t.Errorf("Monthly = %+v, want limit/remaining 21.27 and used 0.00", result.Monthly)
		}
		assertStrings(t, result.Warnings, []string{
			"按量餘額 · $",
			"今日消耗: 0.00 $",
			"本週消耗: 0.00 $",
			"本月消耗: 0.00 $",
		})
	})

	t.Run("derives used from total-remaining and remaining from total-used", func(t *testing.T) {
		fromRemaining, err := FetchProxyHubUsage(context.Background(),
			cannedHTTPDoer{body: `{"success":true,"data":[{"isValid":true,"planName":"Max · 月額度","remaining":40,"total":100,"unit":"$"}]}`}, "k")
		if err != nil {
			t.Fatalf("FetchProxyHubUsage: %v", err)
		}
		if fromRemaining.Monthly.Used != "60.00" || fromRemaining.Monthly.Remaining != "40.00" {
			t.Errorf("Monthly = %+v, want used 60.00 remaining 40.00", fromRemaining.Monthly)
		}

		fromUsed, err := FetchProxyHubUsage(context.Background(),
			cannedHTTPDoer{body: `{"success":true,"data":[{"isValid":true,"planName":"Max · 月額度","used":25,"total":100,"unit":"$"}]}`}, "k")
		if err != nil {
			t.Fatalf("FetchProxyHubUsage: %v", err)
		}
		if fromUsed.Monthly.Used != "25.00" || fromUsed.Monthly.Remaining != "75.00" {
			t.Errorf("Monthly = %+v, want used 25.00 remaining 75.00", fromUsed.Monthly)
		}
	})

	t.Run("isValid: false surfaces an invalid-account warning", func(t *testing.T) {
		result, err := FetchProxyHubUsage(context.Background(),
			cannedHTTPDoer{body: `{"success":true,"data":[{"isValid":false,"planName":"按量餘額","remaining":5,"unit":"USD"}]}`}, "k")
		if err != nil {
			t.Fatalf("FetchProxyHubUsage: %v", err)
		}
		if !containsString(result.Warnings, "账户状态: 无效") {
			t.Errorf("Warnings = %v, want an invalid-account line", result.Warnings)
		}
	})

	t.Run("success:false returns the API message as an error", func(t *testing.T) {
		_, err := FetchProxyHubUsage(context.Background(),
			cannedHTTPDoer{body: `{"success":false,"message":"无效的 API 密钥","code":"INVALID_API_KEY"}`}, "k")
		if err == nil {
			t.Fatal("err = nil, want an error")
		}
		if !strings.Contains(err.Error(), "ProxyHub query failed") || !strings.Contains(err.Error(), "无效的 API 密钥") {
			t.Errorf("err = %v, want API message", err)
		}
	})

	t.Run("empty data falls back to 查询失败", func(t *testing.T) {
		_, err := FetchProxyHubUsage(context.Background(), cannedHTTPDoer{body: `{"success":true,"data":[]}`}, "k")
		if err == nil || !strings.Contains(err.Error(), "查询失败") {
			t.Errorf("err = %v, want 查询失败", err)
		}
	})

	t.Run("HTTP 401 decodes the relay message and code", func(t *testing.T) {
		client := cannedHTTPDoer{
			statusCode: http.StatusUnauthorized,
			body:       `{"success":false,"message":"无效的 API 密钥","code":"INVALID_API_KEY"}`,
		}
		_, err := FetchProxyHubUsage(context.Background(), client, "bad-key")
		if err == nil || !strings.Contains(err.Error(), "ProxyHub API returned 401") ||
			!strings.Contains(err.Error(), "无效的 API 密钥") ||
			!strings.Contains(err.Error(), "INVALID_API_KEY") {
			t.Errorf("err = %v, want status, message and code", err)
		}
	})

	t.Run("plain non-JSON error falls back to status text", func(t *testing.T) {
		_, err := FetchProxyHubUsage(context.Background(),
			cannedHTTPDoer{statusCode: http.StatusUnauthorized, body: "Unauthorized"}, "k")
		if err == nil || !strings.Contains(err.Error(), "ProxyHub API returned 401") {
			t.Errorf("err = %v, want ProxyHub API returned 401", err)
		}
	})
}

func TestProxyHubBalanceHandler(t *testing.T) {
	t.Run("real Max probe payload maps to BalanceResult", func(t *testing.T) {
		result, err := FetchProxyHubBalance(context.Background(), cannedHTTPDoer{body: proxyHubMaxProbe}, "test-key")
		if err != nil {
			t.Fatalf("FetchProxyHubBalance: %v", err)
		}
		if result.Provider != "proxyhub" {
			t.Errorf("provider = %q, want proxyhub", result.Provider)
		}
		if !result.IsAvailable {
			t.Error("isAvailable = false, want true")
		}
		if len(result.BalanceInfos) != 1 {
			t.Fatalf("balanceInfos length = %d, want 1", len(result.BalanceInfos))
		}
		info := result.BalanceInfos[0]
		if info.Currency != "$" || info.Available != "493.14" {
			t.Errorf("info = (%q, %q), want ($, 493.14)", info.Currency, info.Available)
		}
		assertPtr(t, "total", info.Total, "513.80")
		assertPtr(t, "used", info.Used, "20.66")
	})

	t.Run("wallet probe payload reports remaining as available and total", func(t *testing.T) {
		result, err := FetchProxyHubBalance(context.Background(), cannedHTTPDoer{body: proxyHubWalletProbe}, "test-key")
		if err != nil {
			t.Fatalf("FetchProxyHubBalance: %v", err)
		}
		if len(result.BalanceInfos) != 1 {
			t.Fatalf("balanceInfos length = %d, want 1", len(result.BalanceInfos))
		}
		info := result.BalanceInfos[0]
		if info.Available != "21.27" {
			t.Errorf("available = %q, want 21.27", info.Available)
		}
		assertPtr(t, "total", info.Total, "21.27")
		assertNilPtr(t, "used", info.Used)
	})

	t.Run("isValid: false marks the account unavailable", func(t *testing.T) {
		result, err := FetchProxyHubBalance(context.Background(),
			cannedHTTPDoer{body: `{"success":true,"data":[{"isValid":false,"planName":"按量餘額","remaining":10,"unit":"USD"}]}`}, "k")
		if err != nil {
			t.Fatalf("FetchProxyHubBalance: %v", err)
		}
		if result.IsAvailable {
			t.Error("isAvailable = true, want false")
		}
	})

	t.Run("consumption-only payload is unexpected", func(t *testing.T) {
		_, err := FetchProxyHubBalance(context.Background(),
			cannedHTTPDoer{body: `{"success":true,"data":[{"isValid":true,"planName":"今日消耗","unit":"$","used":1}]}`}, "k")
		if err == nil || !strings.Contains(err.Error(), "Unexpected ProxyHub API response format") {
			t.Errorf("err = %v, want unexpected format", err)
		}
	})

	t.Run("API error surfaces status code", func(t *testing.T) {
		_, err := FetchProxyHubBalance(context.Background(),
			cannedHTTPDoer{statusCode: http.StatusUnauthorized, body: "Unauthorized"}, "k")
		if err == nil || !strings.Contains(err.Error(), "ProxyHub API returned 401") {
			t.Errorf("err = %v, want ProxyHub API returned 401", err)
		}
	})
}

// TestProxyHubHandlerRequest verifies the outbound contract from ccswitch:
// GET the cc-usage URL with platform=openai and Authorization: Bearer <apiKey>.
func TestProxyHubHandlerRequest(t *testing.T) {
	var gotURL, gotAuth, gotMethod string
	client := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		gotURL = req.URL.String()
		gotAuth = req.Header.Get("Authorization")
		gotMethod = req.Method
		return cannedHTTPDoer{body: proxyHubMaxProbe}.Do(req)
	})

	if _, err := FetchProxyHubUsage(context.Background(), client, "sk-test-key"); err != nil {
		t.Fatalf("FetchProxyHubUsage: %v", err)
	}
	if gotURL != "https://api-proxyhub.jzzcg.com/proxyhub/cc-usage?platform=openai" {
		t.Errorf("url = %q, want ProxyHub cc-usage?platform=openai", gotURL)
	}
	if gotAuth != "Bearer sk-test-key" {
		t.Errorf("Authorization = %q, want Bearer sk-test-key", gotAuth)
	}
	if gotMethod != http.MethodGet {
		t.Errorf("method = %q, want GET", gotMethod)
	}
}
