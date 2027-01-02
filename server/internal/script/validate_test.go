package script

import (
	"strings"
	"testing"
)

func TestValidateSource(t *testing.T) {
	valid := []string{
		``,
		`   `,
		`(http, kind, subscription, provider) => ({ fiveHour: null, weekly: null, monthly: null })`,
		`(function (http) { return 1; })`,
		// Syntax-valid but throws when evaluated: save validation only compiles.
		`throw new Error("must not execute at save time");`,
	}
	for _, source := range valid {
		if err := ValidateSource(source); err != nil {
			t.Errorf("ValidateSource(%q) = %v, want nil", source, err)
		}
	}

	invalid := []string{
		`function (`,
		`(http) => { return ;`,
		`function (http, kind, subscription, provider) { return {}; }`,
	}
	for _, source := range invalid {
		err := ValidateSource(source)
		if err == nil || !strings.Contains(strings.ToLower(err.Error()), "syntax") {
			t.Errorf("ValidateSource(%q) = %v, want syntax error", source, err)
		}
	}

	tooLong := strings.Repeat("a", 64*1024+1)
	if err := ValidateSource(tooLong); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Errorf("ValidateSource(too long) = %v, want length error", err)
	}
}

func TestValidateUsageResult(t *testing.T) {
	valid := []struct {
		name string
		raw  string
	}{
		{"string windows", `{"provider":"evil","fiveHour":{"limit":"100","used":"25","remaining":"75","resetTime":"2099-01-01T00:00:00Z"},"weekly":null,"monthly":null}`},
		{"number windows normalize to strings", `{"fiveHour":{"limit":100,"used":25.5,"remaining":74.5,"resetTime":null},"weekly":null,"monthly":null}`},
		{"monthly only with warnings", `{"fiveHour":null,"weekly":null,"monthly":{"limit":"10","used":"2","remaining":"8"},"warnings":["note"]}`},
		{"optional blocks", `{"weekly":{"limit":"1","used":"0","remaining":"1","resetTime":null},"parallel":{"limit":"3"},"membership":{"level":"pro"},"boosterWallet":{"balance":{"amount":"1","amountLeft":"1","unit":"USD","type":"x"},"monthlyUsed":{"currency":"USD","priceInCents":"100"},"status":"ok"}}`},
	}
	for _, tc := range valid {
		t.Run(tc.name, func(t *testing.T) {
			result, err := ValidateUsageResult([]byte(tc.raw), "relay")
			if err != nil {
				t.Fatalf("ValidateUsageResult: %v", err)
			}
			if result.Provider != "relay" {
				t.Errorf("provider = %q, want host-filled relay", result.Provider)
			}
			if result.FiveHour == nil && result.Weekly == nil && result.Monthly == nil {
				t.Error("all windows nil after validation")
			}
		})
	}

	numberResult, err := ValidateUsageResult([]byte(valid[1].raw), "relay")
	if err != nil {
		t.Fatalf("number window: %v", err)
	}
	if numberResult.FiveHour.Limit != "100" || numberResult.FiveHour.Used != "25.5" ||
		numberResult.FiveHour.Remaining != "74.5" || numberResult.FiveHour.ResetTime != nil {
		t.Errorf("normalized window = %+v", numberResult.FiveHour)
	}

	invalid := []struct {
		name         string
		raw          string
		wantContains []string
	}{
		{"not object", `[]`, []string{"object"}},
		{"null", `null`, []string{"object"}},
		{"no windows", `{"fiveHour":null,"weekly":null,"monthly":null}`, []string{"fiveHour"}},
		{"window not object", `{"fiveHour":"x","weekly":null,"monthly":null}`, []string{"fiveHour", "object"}},
		{"missing limit", `{"fiveHour":{"used":"1","remaining":"1"},"weekly":null,"monthly":null}`, []string{"fiveHour.limit", "required"}},
		{"bad used type", `{"fiveHour":{"limit":"1","used":true,"remaining":"1"},"weekly":null,"monthly":null}`, []string{"fiveHour.used", "string or number"}},
		{"bad resetTime", `{"fiveHour":{"limit":"1","used":"0","remaining":"1","resetTime":123},"weekly":null,"monthly":null}`, []string{"fiveHour.resetTime", "string"}},
		{"bad warnings", `{"fiveHour":{"limit":"1","used":"0","remaining":"1"},"warnings":"x"}`, []string{"warnings"}},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ValidateUsageResult([]byte(tc.raw), "relay")
			if err == nil {
				t.Fatal("ValidateUsageResult succeeded, want error")
			}
			for _, want := range tc.wantContains {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error = %q, want substring %q", err.Error(), want)
				}
			}
		})
	}
}

func TestValidateBalanceResult(t *testing.T) {
	valid := []struct {
		name string
		raw  string
	}{
		{"strings", `{"provider":"evil","isAvailable":true,"balanceInfos":[{"currency":"USD","available":"12.50","total":null,"toppedUp":"10","granted":null,"used":"1","frozen":null}]}`},
		{"numbers normalized", `{"isAvailable":true,"balanceInfos":[{"currency":"CNY","available":12.5,"total":20,"toppedUp":10,"granted":null,"used":7.5,"frozen":0}]}`},
		{"unavailable empty infos", `{"isAvailable":false,"balanceInfos":[]}`},
	}
	for _, tc := range valid {
		t.Run(tc.name, func(t *testing.T) {
			result, err := ValidateBalanceResult([]byte(tc.raw), "relay")
			if err != nil {
				t.Fatalf("ValidateBalanceResult: %v", err)
			}
			if result.Provider != "relay" {
				t.Errorf("provider = %q, want relay", result.Provider)
			}
		})
	}

	numberResult, err := ValidateBalanceResult([]byte(valid[1].raw), "relay")
	if err != nil {
		t.Fatalf("number balance: %v", err)
	}
	info := numberResult.BalanceInfos[0]
	if info.Available != "12.5" || info.Total == nil || *info.Total != "20" ||
		info.ToppedUp == nil || *info.ToppedUp != "10" || info.Granted != nil ||
		info.Used == nil || *info.Used != "7.5" || info.Frozen == nil || *info.Frozen != "0" {
		t.Errorf("normalized balance info = %+v", info)
	}

	invalid := []struct {
		name         string
		raw          string
		wantContains []string
	}{
		{"not object", `"x"`, []string{"object"}},
		{"missing isAvailable", `{"balanceInfos":[]}`, []string{"isAvailable", "required"}},
		{"bad isAvailable", `{"isAvailable":"yes","balanceInfos":[]}`, []string{"isAvailable", "boolean"}},
		{"missing balanceInfos", `{"isAvailable":false}`, []string{"balanceInfos", "required"}},
		{"infos not array", `{"isAvailable":true,"balanceInfos":{}}`, []string{"balanceInfos", "array"}},
		{"available true empty", `{"isAvailable":true,"balanceInfos":[]}`, []string{"balanceInfos"}},
		{"item not object", `{"isAvailable":true,"balanceInfos":["x"]}`, []string{"balanceInfos[0]", "object"}},
		{"missing currency", `{"isAvailable":true,"balanceInfos":[{"available":"1"}]}`, []string{"balanceInfos[0].currency", "required"}},
		{"empty currency", `{"isAvailable":true,"balanceInfos":[{"currency":"","available":"1"}]}`, []string{"balanceInfos[0].currency"}},
		{"bad available", `{"isAvailable":true,"balanceInfos":[{"currency":"USD","available":null}]}`, []string{"balanceInfos[0].available", "required"}},
		{"bad total", `{"isAvailable":true,"balanceInfos":[{"currency":"USD","available":"1","total":true}]}`, []string{"balanceInfos[0].total", "string or number"}},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ValidateBalanceResult([]byte(tc.raw), "relay")
			if err == nil {
				t.Fatal("ValidateBalanceResult succeeded, want error")
			}
			for _, want := range tc.wantContains {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error = %q, want substring %q", err.Error(), want)
				}
			}
		})
	}
}
