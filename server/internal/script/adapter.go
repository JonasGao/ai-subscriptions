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
	return &scriptUsageAdapter{scriptQuery: &scriptQuery{
		runtime: a.runtime, provider: provider, subscription: subscription, kind: "usage",
	}}, true
}

func (a *Adapter) BalanceHandler(provider providers.Provider, subscription providers.ScriptSubscription) (providers.BalanceHandler, bool) {
	return &scriptBalanceAdapter{scriptQuery: &scriptQuery{
		runtime: a.runtime, provider: provider, subscription: subscription, kind: "balance",
	}}, true
}

type scriptQuery struct {
	runtime      *Runtime
	provider     providers.Provider
	subscription providers.ScriptSubscription
	kind         string
}

func (q *scriptQuery) run(ctx context.Context, credentials map[string]string) (RunResult, error) {
	if q.runtime == nil {
		return RunResult{}, errors.New("Script runtime is not configured")
	}
	timeout := time.Duration(q.provider.EffectiveScriptTimeoutSeconds()) * time.Second
	config := make(map[string]string, len(q.provider.Config))
	for key, value := range q.provider.Config {
		config[key] = value
	}
	credentialCopy := make(map[string]string, len(credentials))
	for key, value := range credentials {
		credentialCopy[key] = value
	}
	return q.runtime.Run(ctx, RunRequest{
		Script: q.provider.Script,
		Kind:   q.kind,
		Subscription: SubscriptionInput{
			ID:               q.subscription.ID,
			Name:             q.subscription.Name,
			Provider:         q.subscription.Provider,
			ProviderCustom:   q.subscription.ProviderCustom,
			SubscriptionType: q.subscription.SubscriptionType,
			PlanID:           q.subscription.PlanID,
			Credentials:      credentialCopy,
		},
		Provider: ProviderInput{
			ID:      q.provider.ID,
			Name:    q.provider.Name,
			Website: q.provider.Website,
			Config:  config,
		},
		Timeout:   timeout,
		MemoryMiB: q.provider.EffectiveScriptMemoryMiB(),
	})
}

func (q *scriptQuery) TestConnection(ctx context.Context, credentials map[string]string) (providers.ConnectionResult, error) {
	if _, err := q.run(ctx, credentials); err != nil {
		return providers.ConnectionResult{OK: false, Message: err.Error()}, nil
	}
	return providers.ConnectionResult{OK: true, Message: "连接成功"}, nil
}

type scriptUsageAdapter struct {
	*scriptQuery
}

func (a *scriptUsageAdapter) FetchUsage(ctx context.Context, credentials map[string]string) (providers.UsageResult, error) {
	result, err := a.run(ctx, credentials)
	if err != nil {
		return providers.UsageResult{}, err
	}
	if result.Usage == nil {
		return providers.UsageResult{}, errors.New("Script did not return a usage result")
	}
	return *result.Usage, nil
}

type scriptBalanceAdapter struct {
	*scriptQuery
}

func (a *scriptBalanceAdapter) FetchBalance(ctx context.Context, credentials map[string]string) (providers.BalanceResult, error) {
	result, err := a.run(ctx, credentials)
	if err != nil {
		return providers.BalanceResult{}, err
	}
	if result.Balance == nil {
		return providers.BalanceResult{}, errors.New("Script did not return a balance result")
	}
	return *result.Balance, nil
}
