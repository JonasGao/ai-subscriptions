package providers

// CapabilityKind names one of the three query capabilities a provider declares
// (ADR-0020).
type CapabilityKind string

const (
	CapabilityUsage   CapabilityKind = "usage"
	CapabilityBalance CapabilityKind = "balance"
	CapabilityModels  CapabilityKind = "models"
)

const (
	// AdapterScript is the reserved adapter name meaning "this provider's
	// script" (#54). Scripts are provider-scoped and cover usage and balance.
	AdapterScript = "script"
	// AdapterOpenAICompatible is the built-in adapter serving the generic
	// OpenAI-compatible model list endpoint declared by modelsApiUrl.
	AdapterOpenAICompatible = "openai-compatible"
)

// CapabilityDeclaration states whether a capability is supported and, when it
// is, the name of the query adapter bound to it.
type CapabilityDeclaration struct {
	Supported bool   `json:"supported"`
	Adapter   string `json:"adapter,omitempty"`
}

// Capabilities is a provider's three query capability declarations.
type Capabilities struct {
	Usage   CapabilityDeclaration `json:"usage"`
	Balance CapabilityDeclaration `json:"balance"`
	Models  CapabilityDeclaration `json:"models"`
}

// PlanCapabilities overrides provider-level capability declarations for one
// plan. A nil entry inherits the provider declaration.
type PlanCapabilities struct {
	Usage   *CapabilityDeclaration `json:"usage,omitempty"`
	Balance *CapabilityDeclaration `json:"balance,omitempty"`
	Models  *CapabilityDeclaration `json:"models,omitempty"`
}

func capabilityPointer(kind CapabilityKind, usage, balance, models *CapabilityDeclaration) *CapabilityDeclaration {
	switch kind {
	case CapabilityUsage:
		return usage
	case CapabilityBalance:
		return balance
	case CapabilityModels:
		return models
	}
	return nil
}

func (c *PlanCapabilities) forKind(kind CapabilityKind) *CapabilityDeclaration {
	if c == nil {
		return nil
	}
	return capabilityPointer(kind, c.Usage, c.Balance, c.Models)
}

// Declaration returns a pointer to the provider capability declaration for
// kind, or nil for an unknown kind.
func (c *Capabilities) Declaration(kind CapabilityKind) *CapabilityDeclaration {
	if c == nil {
		return nil
	}
	return capabilityPointer(kind, &c.Usage, &c.Balance, &c.Models)
}

func (c Capabilities) forKind(kind CapabilityKind) CapabilityDeclaration {
	declaration := c.Declaration(kind)
	if declaration == nil {
		return CapabilityDeclaration{}
	}
	return *declaration
}

// EffectiveCapability returns the declaration that applies to a provider and
// plan: a plan-level override wins, otherwise the provider declaration.
func EffectiveCapability(provider Provider, planID string, kind CapabilityKind) CapabilityDeclaration {
	if planID != "" {
		for _, plan := range provider.Plans {
			if plan.ID != planID {
				continue
			}
			if override := plan.Capabilities.forKind(kind); override != nil {
				return *override
			}
			break
		}
	}
	return provider.Capabilities.forKind(kind)
}

// ProviderSupportsSubscriptionType reports whether the provider declares the
// subscription type. An absent/empty declaration defaults to both types so
// records created before declarations landed keep working.
func ProviderSupportsSubscriptionType(provider Provider, subscriptionType string) bool {
	if len(provider.SubscriptionTypes) == 0 {
		return subscriptionType == "recurring" || subscriptionType == "one-time"
	}
	for _, declared := range provider.SubscriptionTypes {
		if declared == subscriptionType {
			return true
		}
	}
	return false
}

// DefaultSubscriptionTypes is the declaration built-in providers start with.
func DefaultSubscriptionTypes() []string {
	return []string{"recurring", "one-time"}
}
