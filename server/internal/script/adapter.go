package script

import (
	"context"
	"errors"
	"time"

	"ai-subscriptions/internal/providers"
)

// Adapter implements providers.ScriptAdapter over a Runtime. It is attached
// to the adapter resolver by HTTP routes, test connection and calibration so
// every script execution follows the same path (#54).
type Adapter struct {
	runtime *Runtime
}

// NewAdapter binds a Runtime to the provider adapter contract. A nil runtime
// falls back to a default Runtime.
func NewAdapter(runtime *Runtime) *Adapter {
	if runtime == nil {
		runtime = New()
	}
	return &Adapter{runtime: runtime}
}

func (a *Adapter) UsageHandler(provider providers.Provider, subscription providers.ScriptSubscription) (providers.UsageHandler, bool) {
	return &scriptUsageHandler{handler: &scriptHandler{
		runtime: a.runtime, provider: provider, subscription: subscription, kind: "usage",
	}}, true
}

func (a *Adapter) BalanceHandler(provider providers.Provider, subscription providers.ScriptSubscription) (providers.BalanceHandler, bool) {
	return &scriptBalanceHandler{handler: &scriptHandler{
		runtime: a.runtime, provider: provider, subscription: subscription, kind: "balance",
	}}, true
}

type scriptHandler struct {
	runtime      *Runtime
	provider     providers.Provider
	subscription providers.ScriptSubscription
	kind         string
}

func (h *scriptHandler) run(ctx context.Context, credentials map[string]string) (RunResult, error) {
	if h.runtime == nil {
		return RunResult{}, errors.New("Script runtime is not configured")
	}
	timeout := time.Duration(h.provider.EffectiveScriptTimeoutSeconds()) * time.Second
	config := make(map[string]string, len(h.provider.Config))
	for key, value := range h.provider.Config {
		config[key] = value
	}
	credentialCopy := make(map[string]string, len(credentials))
	for key, value := range credentials {
		credentialCopy[key] = value
	}
	return h.runtime.Run(ctx, RunRequest{
		Script: h.provider.Script,
		Kind:   h.kind,
		Subscription: SubscriptionInput{
			ID:               h.subscription.ID,
			Name:             h.subscription.Name,
			Provider:         h.subscription.Provider,
			ProviderCustom:   h.subscription.ProviderCustom,
			SubscriptionType: h.subscription.SubscriptionType,
			PlanID:           h.subscription.PlanID,
			Credentials:      credentialCopy,
		},
		Provider: ProviderInput{
			ID:      h.provider.ID,
			Name:    h.provider.Name,
			Website: h.provider.Website,
			Config:  config,
		},
		Timeout:   timeout,
		MemoryMiB: h.provider.EffectiveScriptMemoryMiB(),
	})
}

type scriptUsageHandler struct {
	handler *scriptHandler
}

func (h *scriptUsageHandler) FetchUsage(ctx context.Context, credentials map[string]string) (providers.UsageResult, error) {
	result, err := h.handler.run(ctx, credentials)
	if err != nil {
		return providers.UsageResult{}, err
	}
	if result.Usage == nil {
		return providers.UsageResult{}, errors.New("Script did not return a usage result")
	}
	return *result.Usage, nil
}

func (h *scriptUsageHandler) TestConnection(ctx context.Context, credentials map[string]string) (providers.ConnectionResult, error) {
	if _, err := h.handler.run(ctx, credentials); err != nil {
		return providers.ConnectionResult{OK: false, Message: err.Error()}, nil
	}
	return providers.ConnectionResult{OK: true, Message: "连接成功"}, nil
}

type scriptBalanceHandler struct {
	handler *scriptHandler
}

func (h *scriptBalanceHandler) FetchBalance(ctx context.Context, credentials map[string]string) (providers.BalanceResult, error) {
	result, err := h.handler.run(ctx, credentials)
	if err != nil {
		return providers.BalanceResult{}, err
	}
	if result.Balance == nil {
		return providers.BalanceResult{}, errors.New("Script did not return a balance result")
	}
	return *result.Balance, nil
}

func (h *scriptBalanceHandler) TestConnection(ctx context.Context, credentials map[string]string) (providers.ConnectionResult, error) {
	if _, err := h.handler.run(ctx, credentials); err != nil {
		return providers.ConnectionResult{OK: false, Message: err.Error()}, nil
	}
	return providers.ConnectionResult{OK: true, Message: "连接成功"}, nil
}
