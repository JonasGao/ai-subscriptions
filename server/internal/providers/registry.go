// Package providers defines the provider/plan/credential types, the pure
// plan-selection and capability-enrichment rules, and the built-in query
// helpers implemented in Go.
//
// Provider records are SQLite data (ADR-0020). Built-in definitions live under
// seeddata as initialization data only; runtime lookup goes through a read-only
// Catalog supplied by the store, never through code constants. This package
// must not import the store (the store depends on these types).
package providers

// CredentialField describes one credential input for a provider. Values live
// on subscriptions; the provider record only declares the shape.
type CredentialField struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	Type     string `json:"type"`
	Required bool   `json:"required"`
}

// PlanDefinition subdivides a provider's recurring subscriptions (ADR-0005).
// A plan may override the provider-level usage/models endpoint.
type PlanDefinition struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// UsageAPIURL is the plan-level usage endpoint. Absent means the plan has
	// no usage query.
	UsageAPIURL string `json:"usageApiUrl,omitempty"`
	// ModelsAPIURL overrides the provider-level model list endpoint.
	ModelsAPIURL string `json:"modelsApiUrl,omitempty"`
	// ModelsRequireCredentials is a tri-state: nil means "inherit the
	// provider flag (default true)", non-nil overrides it. Public endpoints
	// (e.g. alibaba coding-plan) opt out with false.
	ModelsRequireCredentials *bool `json:"modelsRequireCredentials,omitempty"`
	// Capabilities overrides the provider-level capability declarations for
	// this plan (ADR-0020). Only built-in providers seed plan overrides; a
	// plan override wins over the provider declaration for that plan.
	Capabilities *PlanCapabilities `json:"capabilities,omitempty"`
}

// Provider is one provider record (ADR-0020).
type Provider struct {
	ID                       string            `json:"id"`
	Name                     string            `json:"name"`
	Description              string            `json:"description,omitempty"`
	Website                  string            `json:"website,omitempty"`
	BalanceAPIURL            string            `json:"balanceApiUrl,omitempty"`
	UsageAPIURL              string            `json:"usageApiUrl,omitempty"`
	ModelsAPIURL             string            `json:"modelsApiUrl,omitempty"`
	ModelsRequireCredentials *bool             `json:"modelsRequireCredentials,omitempty"`
	CredentialFields         []CredentialField `json:"credentialFields,omitempty"`
	Plans                    []PlanDefinition  `json:"plans,omitempty"`
	// SubscriptionTypes declares the subscription types this provider supports
	// ("recurring", "one-time"). Built-in providers default to both.
	SubscriptionTypes []string `json:"subscriptionTypes"`
	// Capabilities declares the usage/balance/models query capabilities and the
	// adapter bound to each enabled capability.
	Capabilities Capabilities `json:"capabilities"`
	// Script is the provider's script adapter source (#54). It must evaluate to
	// a function (http, kind, subscription, provider) => result.
	Script string `json:"script,omitempty"`
	// Config holds user-defined string key/value pairs handed to the script as
	// provider.config (#54), for example the site's base URL.
	Config map[string]string `json:"config,omitempty"`
	// ScriptTimeoutSeconds overrides the default script timeout (0 = default).
	ScriptTimeoutSeconds int `json:"scriptTimeoutSeconds,omitempty"`
	// ScriptMemoryMiB overrides the default script memory limit (0 = default).
	ScriptMemoryMiB int `json:"scriptMemoryMiB,omitempty"`
	// Enabled is false for a disabled provider: it stays resolvable for
	// existing subscriptions and tools but is hidden from new-record options.
	// Pointer + omitempty keeps the built-in seed file definition-only while
	// database rows always serialise true or false.
	Enabled *bool `json:"enabled,omitempty"`
	// IsBuiltin marks providers seeded from the built-in definitions.
	IsBuiltin *bool `json:"isBuiltin,omitempty"`
	// Deleted marks a tombstoned built-in provider; only the management
	// listing (includeDeleted) includes such rows so they can be restored.
	Deleted bool `json:"deleted,omitempty"`
}
