package script

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/dop251/goja"

	"ai-subscriptions/internal/providers"
)

// ValidateSource checks a script source without evaluating it: length bound
// first, then a compile-only syntax check (goja.Compile never runs the script).
func ValidateSource(source string) error {
	if len(source) > providers.MaxScriptBytes {
		return fmt.Errorf("Script exceeds maximum length of %d bytes", providers.MaxScriptBytes)
	}
	if strings.TrimSpace(source) == "" {
		return nil
	}
	if _, err := goja.Compile("script.js", source, false); err != nil {
		return fmt.Errorf("Script syntax error: %v", err)
	}
	return nil
}

// ValidateUsageResult validates and normalizes a script's usage return value
// against the UsageResult wire shape. Numeric window fields accept JSON
// strings or numbers and normalize to strings; provider is always filled by
// the host. Errors name the offending field path.
func ValidateUsageResult(raw []byte, providerID string) (providers.UsageResult, error) {
	obj, err := decodeJSONObject(raw, "usage result")
	if err != nil {
		return providers.UsageResult{}, err
	}
	result := providers.UsageResult{Provider: providerID}
	anyWindow := false
	windows := []struct {
		key    string
		target **providers.UsageWindow
	}{
		{"fiveHour", &result.FiveHour},
		{"weekly", &result.Weekly},
		{"monthly", &result.Monthly},
	}
	for _, window := range windows {
		value, present := obj[window.key]
		if !present || isJSONNull(value) {
			continue
		}
		anyWindow = true
		decoded, err := decodeUsageWindow(value, "usage result "+window.key)
		if err != nil {
			return providers.UsageResult{}, err
		}
		*window.target = decoded
	}
	if !anyWindow {
		return providers.UsageResult{}, fmt.Errorf("usage result: at least one of fiveHour, weekly, monthly is required")
	}
	if value, present := obj["warnings"]; present && !isJSONNull(value) {
		var warnings []string
		if err := json.Unmarshal(value, &warnings); err != nil {
			return providers.UsageResult{}, fmt.Errorf("usage result warnings must be an array of strings")
		}
		result.Warnings = warnings
	}
	if value, present := obj["boosterWallet"]; present && !isJSONNull(value) {
		var wallet providers.UsageBoosterWallet
		if err := json.Unmarshal(value, &wallet); err != nil {
			return providers.UsageResult{}, fmt.Errorf("usage result boosterWallet is invalid: %v", err)
		}
		result.BoosterWallet = &wallet
	}
	if value, present := obj["parallel"]; present && !isJSONNull(value) {
		var parallel providers.UsageParallel
		if err := json.Unmarshal(value, &parallel); err != nil {
			return providers.UsageResult{}, fmt.Errorf("usage result parallel is invalid: %v", err)
		}
		result.Parallel = &parallel
	}
	if value, present := obj["membership"]; present && !isJSONNull(value) {
		var membership providers.UsageMembership
		if err := json.Unmarshal(value, &membership); err != nil {
			return providers.UsageResult{}, fmt.Errorf("usage result membership is invalid: %v", err)
		}
		result.Membership = &membership
	}
	return result, nil
}

func decodeUsageWindow(raw json.RawMessage, path string) (*providers.UsageWindow, error) {
	obj, err := decodeJSONObject(raw, path)
	if err != nil {
		return nil, fmt.Errorf("%s must be an object or null", path)
	}
	window := &providers.UsageWindow{}
	fields := []struct {
		key  string
		dest *string
	}{
		{"limit", &window.Limit},
		{"used", &window.Used},
		{"remaining", &window.Remaining},
	}
	for _, field := range fields {
		value, present := obj[field.key]
		if !present || isJSONNull(value) {
			return nil, fmt.Errorf("%s.%s is required", path, field.key)
		}
		text, err := stringOrNumber(value, path+"."+field.key)
		if err != nil {
			return nil, err
		}
		*field.dest = text
	}
	if value, present := obj["resetTime"]; present && !isJSONNull(value) {
		var resetTime string
		if err := json.Unmarshal(value, &resetTime); err != nil {
			return nil, fmt.Errorf("%s.resetTime must be a string or null", path)
		}
		window.ResetTime = &resetTime
	}
	return window, nil
}

// ValidateBalanceResult validates and normalizes a script's balance return
// value against the BalanceResult wire shape. provider is filled by the host.
func ValidateBalanceResult(raw []byte, providerID string) (providers.BalanceResult, error) {
	obj, err := decodeJSONObject(raw, "balance result")
	if err != nil {
		return providers.BalanceResult{}, err
	}
	value, present := obj["isAvailable"]
	if !present || isJSONNull(value) {
		return providers.BalanceResult{}, fmt.Errorf("balance result isAvailable is required")
	}
	var isAvailable bool
	if err := json.Unmarshal(value, &isAvailable); err != nil {
		return providers.BalanceResult{}, fmt.Errorf("balance result isAvailable must be a boolean")
	}
	value, present = obj["balanceInfos"]
	if !present || isJSONNull(value) {
		return providers.BalanceResult{}, fmt.Errorf("balance result balanceInfos is required")
	}
	trimmed := bytes.TrimSpace(value)
	if len(trimmed) == 0 || trimmed[0] != '[' {
		return providers.BalanceResult{}, fmt.Errorf("balance result balanceInfos must be an array")
	}
	var rawInfos []json.RawMessage
	if err := json.Unmarshal(trimmed, &rawInfos); err != nil {
		return providers.BalanceResult{}, fmt.Errorf("balance result balanceInfos must be an array")
	}
	if isAvailable && len(rawInfos) == 0 {
		return providers.BalanceResult{}, fmt.Errorf("balance result balanceInfos must contain at least one entry when isAvailable is true")
	}
	infos := make([]providers.BalanceInfo, 0, len(rawInfos))
	for index, rawInfo := range rawInfos {
		path := fmt.Sprintf("balance result balanceInfos[%d]", index)
		infoObj, err := decodeJSONObject(rawInfo, path)
		if err != nil {
			return providers.BalanceResult{}, err
		}
		currencyRaw, present := infoObj["currency"]
		if !present || isJSONNull(currencyRaw) {
			return providers.BalanceResult{}, fmt.Errorf("%s.currency is required", path)
		}
		var currency string
		if err := json.Unmarshal(currencyRaw, &currency); err != nil {
			return providers.BalanceResult{}, fmt.Errorf("%s.currency must be a string", path)
		}
		if currency == "" {
			return providers.BalanceResult{}, fmt.Errorf("%s.currency must not be empty", path)
		}
		availableRaw, present := infoObj["available"]
		if !present || isJSONNull(availableRaw) {
			return providers.BalanceResult{}, fmt.Errorf("%s.available is required", path)
		}
		available, err := stringOrNumber(availableRaw, path+".available")
		if err != nil {
			return providers.BalanceResult{}, err
		}
		info := providers.BalanceInfo{Currency: currency, Available: available}
		optional := []struct {
			key  string
			dest **string
		}{
			{"total", &info.Total},
			{"toppedUp", &info.ToppedUp},
			{"granted", &info.Granted},
			{"used", &info.Used},
			{"frozen", &info.Frozen},
		}
		for _, field := range optional {
			fieldValue, present := infoObj[field.key]
			if !present || isJSONNull(fieldValue) {
				continue
			}
			text, err := stringOrNumber(fieldValue, path+"."+field.key)
			if err != nil {
				return providers.BalanceResult{}, err
			}
			*field.dest = &text
		}
		infos = append(infos, info)
	}
	return providers.BalanceResult{
		Provider:     providerID,
		IsAvailable:  isAvailable,
		BalanceInfos: infos,
	}, nil
}

func decodeJSONObject(raw json.RawMessage, path string) (map[string]json.RawMessage, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, fmt.Errorf("%s must be an object", path)
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &obj); err != nil {
		return nil, fmt.Errorf("%s must be an object", path)
	}
	return obj, nil
}

func isJSONNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

func stringOrNumber(raw json.RawMessage, path string) (string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return "", fmt.Errorf("%s is required", path)
	}
	decoder := json.NewDecoder(bytes.NewReader(trimmed))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return "", fmt.Errorf("%s must be a string or number", path)
	}
	switch typed := value.(type) {
	case string:
		return typed, nil
	case json.Number:
		return typed.String(), nil
	default:
		return "", fmt.Errorf("%s must be a string or number", path)
	}
}
