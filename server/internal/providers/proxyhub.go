package providers

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// --- ProxyHub (https://proxyhub.jzzcg.com) 额度查询 ---
//
// ProxyHub's ccswitch usageScript contract is:
//
//	GET https://api-proxyhub.jzzcg.com/proxyhub/cc-usage?platform=openai
//	Authorization: Bearer <API_KEY>
//
// The envelope is {"success":true,"data":[ ...rows ]}; a failed query carries
// success:false with message/code. The extractor returns r.data verbatim when
// r.success && Array.isArray(r.data) && r.data.length, otherwise
// {isValid:false, invalidMessage: r.message || "查询失败"}.
//
// A live probe (platform=openai, Max plan) returned:
//
//	{"success":true,"data":[
//	  {"extra":"重置 12-16 17:42","isValid":true,"planName":"Max · 今日消耗","unit":"$","used":3.5492555243},
//	  {"extra":"重置 12-21 17:42","isValid":true,"planName":"Max · 本週消耗","unit":"$","used":20.664362452},
//	  {"extra":"重置 01-13 17:42","isValid":true,"planName":"Max · 月額度","remaining":493.135637548,"total":513.8,"unit":"$","used":20.664362452}
//	]}
//
// The same endpoint without platform=openai returns the pay-as-you-go shape:
// a "按量餘額" row carrying only remaining, plus today/week/month consumption
// rows. Only a row with total (or, failing that, remaining) can drive a
// UsageWindow; consumption-only rows have no limit, so — as with the fastai and
// morphapi relays — their metadata rides in UsageResult.warnings. The `extra`
// field is a localized reset label ("重置 MM-DD HH:MM"), not an ISO timestamp,
// so resetTime stays nil rather than guessing a year/timezone for calibration.

const proxyHubUsageURL = "https://api-proxyhub.jzzcg.com/proxyhub/cc-usage?platform=openai"

type proxyHubRow struct {
	Extra     string   `json:"extra"`
	IsValid   *bool    `json:"isValid"`
	PlanName  string   `json:"planName"`
	Unit      string   `json:"unit"`
	Used      *float64 `json:"used"`
	Remaining *float64 `json:"remaining"`
	Total     *float64 `json:"total"`
}

type proxyHubEnvelope struct {
	Success bool          `json:"success"`
	Message string        `json:"message"`
	Code    string        `json:"code"`
	Data    []proxyHubRow `json:"data"`
}

func (row proxyHubRow) valid() bool {
	return row.IsValid == nil || *row.IsValid
}

func proxyHubUnit(row proxyHubRow) string {
	if row.Unit == "" {
		return "USD"
	}
	return row.Unit
}

func proxyHubPlanName(row proxyHubRow) string {
	if row.PlanName == "" {
		return "余额"
	}
	return row.PlanName
}

// fetchProxyHubRows issues the额度 request shared by both ProxyHub handlers.
func fetchProxyHubRows(ctx context.Context, client HTTPDoer, apiKey string) ([]proxyHubRow, error) {
	response, err := doGET(ctx, client, proxyHubUsageURL, map[string]string{
		"Authorization": "Bearer " + apiKey,
	})
	if err != nil {
		return nil, err
	}
	if !isSuccess(response) {
		status := response.StatusCode
		message := decodeRelayError(response)
		response.Body.Close()
		return nil, fmt.Errorf("ProxyHub API returned %d: %s", status, message)
	}
	defer response.Body.Close()

	var payload proxyHubEnvelope
	if err := json.NewDecoder(response.Body).Decode(&payload); err != nil {
		return nil, err
	}
	if !payload.Success || len(payload.Data) == 0 {
		message := strings.TrimSpace(payload.Message)
		if message == "" {
			message = "查询失败"
		}
		return nil, fmt.Errorf("ProxyHub query failed: %s", message)
	}
	return payload.Data, nil
}

// pickProxyHubPrimary selects the row that carries an actual quota limit: a row
// with total (preferring the monthly one), otherwise a remaining-only wallet
// row such as "按量餘額".
func pickProxyHubPrimary(rows []proxyHubRow) *proxyHubRow {
	var withTotal, withRemaining *proxyHubRow
	for i := range rows {
		row := &rows[i]
		if row.Total != nil {
			if strings.Contains(row.PlanName, "月") ||
				strings.Contains(strings.ToLower(row.PlanName), "month") {
				return row
			}
			if withTotal == nil {
				withTotal = row
			}
		} else if row.Remaining != nil && withRemaining == nil {
			withRemaining = row
		}
	}
	if withTotal != nil {
		return withTotal
	}
	return withRemaining
}

func proxyHubWindow(row *proxyHubRow) *UsageWindow {
	if row.Total != nil {
		limit := *row.Total
		var used, remaining float64
		switch {
		case row.Used != nil && row.Remaining != nil:
			used, remaining = *row.Used, *row.Remaining
		case row.Used != nil:
			used = *row.Used
			remaining = limit - used
		case row.Remaining != nil:
			remaining = *row.Remaining
			used = limit - remaining
		default:
			remaining = limit
		}
		return &UsageWindow{
			Limit:     toFixed2(limit),
			Used:      toFixed2(used),
			Remaining: toFixed2(remaining),
		}
	}
	if row.Remaining != nil {
		amount := toFixed2(*row.Remaining)
		return &UsageWindow{
			Limit:     amount,
			Used:      "0.00",
			Remaining: amount,
		}
	}
	return nil
}

func proxyHubWarnings(rows []proxyHubRow, primary *proxyHubRow) []string {
	warnings := make([]string, 0, len(rows)+1)
	invalid := false
	for i := range rows {
		row := &rows[i]
		if !row.valid() {
			invalid = true
		}
		if row == primary {
			warning := proxyHubPlanName(*row) + " · " + proxyHubUnit(*row)
			if row.Extra != "" {
				warning += " · " + row.Extra
			}
			warnings = append(warnings, warning)
			continue
		}
		if row.Total == nil && row.Remaining == nil && row.Used != nil {
			warning := proxyHubPlanName(*row) + ": " + toFixed2(*row.Used) + " " + proxyHubUnit(*row)
			if row.Extra != "" {
				warning += " · " + row.Extra
			}
			warnings = append(warnings, warning)
		}
	}
	if invalid {
		warnings = append(warnings, "账户状态: 无效")
	}
	return warnings
}

func buildProxyHubUsage(rows []proxyHubRow) UsageResult {
	primary := pickProxyHubPrimary(rows)
	result := UsageResult{
		Provider: "proxyhub",
		Warnings: proxyHubWarnings(rows, primary),
	}
	if primary != nil {
		result.Monthly = proxyHubWindow(primary)
	}
	return result
}

func buildProxyHubBalance(rows []proxyHubRow) (BalanceResult, error) {
	primary := pickProxyHubPrimary(rows)
	if primary == nil {
		return BalanceResult{}, fmt.Errorf("Unexpected ProxyHub API response format")
	}

	var available float64
	switch {
	case primary.Remaining != nil:
		available = *primary.Remaining
	case primary.Total != nil && primary.Used != nil:
		available = *primary.Total - *primary.Used
	case primary.Total != nil:
		available = *primary.Total
	}
	availableStr := toFixed2(available)
	totalStr := availableStr
	if primary.Total != nil {
		totalStr = toFixed2(*primary.Total)
	}
	info := BalanceInfo{
		Currency:  proxyHubUnit(*primary),
		Available: availableStr,
		// A wallet row (按量餘額) reports only its remaining额度, not a top-up
		// total; reflect the queried quota as 总额度 like fastai/morphapi.
		Total: &totalStr,
	}
	if primary.Used != nil {
		usedStr := toFixed2(*primary.Used)
		info.Used = &usedStr
	}

	availableFlag := true
	for i := range rows {
		if !rows[i].valid() {
			availableFlag = false
			break
		}
	}
	return BalanceResult{
		Provider:     "proxyhub",
		IsAvailable:  availableFlag,
		BalanceInfos: []BalanceInfo{info},
	}, nil
}

// --- recurring subscriptions (usage query) ---

type proxyhubUsageHandler struct{ client HTTPDoer }

func (h *proxyhubUsageHandler) FetchUsage(ctx context.Context, credentials map[string]string) (UsageResult, error) {
	rows, err := fetchProxyHubRows(ctx, h.client, credentials["apiKey"])
	if err != nil {
		return UsageResult{}, err
	}
	return buildProxyHubUsage(rows), nil
}

func (h *proxyhubUsageHandler) TestConnection(ctx context.Context, credentials map[string]string) (ConnectionResult, error) {
	return testConnection(ctx, h.client, proxyHubUsageURL, credentials["apiKey"])
}

// FetchProxyHubUsage is the exported entry point for the recurring path.
func FetchProxyHubUsage(ctx context.Context, client HTTPDoer, apiKey string) (UsageResult, error) {
	return (&proxyhubUsageHandler{client: client}).FetchUsage(ctx, map[string]string{"apiKey": apiKey})
}

// --- one-time subscriptions (balance query) ---

type proxyhubBalanceHandler struct{ client HTTPDoer }

func (h *proxyhubBalanceHandler) FetchBalance(ctx context.Context, credentials map[string]string) (BalanceResult, error) {
	rows, err := fetchProxyHubRows(ctx, h.client, credentials["apiKey"])
	if err != nil {
		return BalanceResult{}, err
	}
	return buildProxyHubBalance(rows)
}

func (h *proxyhubBalanceHandler) TestConnection(ctx context.Context, credentials map[string]string) (ConnectionResult, error) {
	return testConnection(ctx, h.client, proxyHubUsageURL, credentials["apiKey"])
}

// FetchProxyHubBalance is the exported entry point for the one-time path.
func FetchProxyHubBalance(ctx context.Context, client HTTPDoer, apiKey string) (BalanceResult, error) {
	return (&proxyhubBalanceHandler{client: client}).FetchBalance(ctx, map[string]string{"apiKey": apiKey})
}

var (
	_ UsageHandler   = (*proxyhubUsageHandler)(nil)
	_ BalanceHandler = (*proxyhubBalanceHandler)(nil)
)
