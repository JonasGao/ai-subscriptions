package providers

// AdapterResolver is the single query-adapter resolution entry (#53,
// ADR-0020). It maps a provider record plus plan to the implementation bound
// to the requested capability. Built-in adapters are registered by name; the
// reserved name "script" refers to the provider's own script adapter (#54),
// which plugs in through WithScriptAdapter.
type AdapterResolver struct {
	client  HTTPDoer
	usage   map[string]UsageHandler
	balance map[string]BalanceHandler
	models  map[string]ModelsHandler
	script  ScriptAdapter
}

// ScriptSubscription carries the subscription identity passed to a script
// adapter (#54): the script receives it as its `subscription` argument.
type ScriptSubscription struct {
	ID               string
	Name             string
	Provider         string
	ProviderCustom   string
	SubscriptionType string
	PlanID           string
}

// ScriptAdapter is the extension point for script-backed providers (#54). It
// resolves the provider's own script into the usage/balance handler contracts,
// bound to the requesting subscription's identity.
type ScriptAdapter interface {
	UsageHandler(provider Provider, subscription ScriptSubscription) (UsageHandler, bool)
	BalanceHandler(provider Provider, subscription ScriptSubscription) (BalanceHandler, bool)
}

// ResolvedAdapter carries the implementation resolved for one capability.
// Only the field matching Kind is populated.
type ResolvedAdapter struct {
	Kind         CapabilityKind
	Name         string
	Usage        UsageHandler
	Balance      BalanceHandler
	Models       ModelsHandler
	ModelsAPIURL string
}

// NewAdapterResolver builds the production resolver with every built-in
// adapter registered by name (usage, balance and models exception handlers).
func NewAdapterResolver(clients ...HTTPDoer) *AdapterResolver {
	client := resolveClient(clients)
	return &AdapterResolver{
		client:  client,
		usage:   UsageHandlers(client),
		balance: BalanceHandlers(client),
		models:  ModelsHandlers(client),
	}
}

// WithScriptAdapter attaches the script adapter (#54) used for providers whose
// capability declaration binds the reserved "script" adapter name.
func (r *AdapterResolver) WithScriptAdapter(script ScriptAdapter) *AdapterResolver {
	r.script = script
	return r
}

// Resolve returns the implementation bound to a provider's declared capability
// for the given plan. ok=false means the capability is unsupported or its
// declared adapter is not available (for example a script adapter before the
// script runtime exists).
func (r *AdapterResolver) Resolve(provider Provider, planID string, kind CapabilityKind, subscriptions ...ScriptSubscription) (ResolvedAdapter, bool) {
	declaration := EffectiveCapability(provider, planID, kind)
	if !declaration.Supported || declaration.Adapter == "" {
		return ResolvedAdapter{}, false
	}
	target := scriptSubscriptionTarget(provider, planID, subscriptions)
	switch kind {
	case CapabilityUsage:
		handler, ok := r.usageHandler(provider, planID, declaration.Adapter, target)
		if !ok || handler == nil {
			return ResolvedAdapter{}, false
		}
		return ResolvedAdapter{Kind: kind, Name: declaration.Adapter, Usage: handler}, true
	case CapabilityBalance:
		handler, ok := r.balanceHandler(provider, planID, declaration.Adapter, target)
		if !ok || handler == nil {
			return ResolvedAdapter{}, false
		}
		return ResolvedAdapter{Kind: kind, Name: declaration.Adapter, Balance: handler}, true
	case CapabilityModels:
		modelsAPIURL := ResolveModelsAPIURL(provider, planID)
		if modelsAPIURL == "" {
			return ResolvedAdapter{}, false
		}
		if declaration.Adapter == AdapterOpenAICompatible {
			return ResolvedAdapter{
				Kind:         kind,
				Name:         declaration.Adapter,
				Models:       genericModelsHandler{client: r.client, modelsAPIURL: modelsAPIURL},
				ModelsAPIURL: modelsAPIURL,
			}, true
		}
		handler := r.models[declaration.Adapter]
		if handler == nil {
			return ResolvedAdapter{}, false
		}
		return ResolvedAdapter{
			Kind:         kind,
			Name:         declaration.Adapter,
			Models:       handler,
			ModelsAPIURL: modelsAPIURL,
		}, true
	}
	return ResolvedAdapter{}, false
}

func scriptSubscriptionTarget(provider Provider, planID string, subscriptions []ScriptSubscription) ScriptSubscription {
	var target ScriptSubscription
	if len(subscriptions) > 0 {
		target = subscriptions[0]
	}
	if target.Provider == "" {
		target.Provider = provider.ID
	}
	if target.PlanID == "" {
		target.PlanID = planID
	}
	return target
}

func (r *AdapterResolver) usageHandler(provider Provider, planID, adapter string, target ScriptSubscription) (UsageHandler, bool) {
	if adapter == AdapterScript {
		if r.script == nil {
			return nil, false
		}
		return r.script.UsageHandler(provider, target)
	}
	handler, ok := r.usage[adapter]
	return handler, ok
}

func (r *AdapterResolver) balanceHandler(provider Provider, planID, adapter string, target ScriptSubscription) (BalanceHandler, bool) {
	if adapter == AdapterScript {
		if r.script == nil {
			return nil, false
		}
		return r.script.BalanceHandler(provider, target)
	}
	handler, ok := r.balance[adapter]
	return handler, ok
}

// ResolveUsageAdapter is the package-level convenience entry over the built-in
// resolver. An optional HTTPDoer overrides DefaultHTTPClient.
func ResolveUsageAdapter(provider Provider, planID string, clients ...HTTPDoer) (UsageHandler, bool) {
	resolved, ok := NewAdapterResolver(clients...).Resolve(provider, planID, CapabilityUsage)
	return resolved.Usage, ok
}

// ResolveBalanceAdapter resolves a provider's balance adapter.
func ResolveBalanceAdapter(provider Provider, planID string, clients ...HTTPDoer) (BalanceHandler, bool) {
	resolved, ok := NewAdapterResolver(clients...).Resolve(provider, planID, CapabilityBalance)
	return resolved.Balance, ok
}

// ResolveModelsAdapter resolves a provider's models adapter plus its endpoint.
func ResolveModelsAdapter(provider Provider, planID string, clients ...HTTPDoer) (ModelsHandler, string, bool) {
	resolved, ok := NewAdapterResolver(clients...).Resolve(provider, planID, CapabilityModels)
	return resolved.Models, resolved.ModelsAPIURL, ok
}

// HasBuiltinAdapter reports whether name is registered as a built-in adapter
// for kind. It lets provider management reject unknown adapter names without
// building a query at request time.
func HasBuiltinAdapter(kind CapabilityKind, name string) bool {
	if name == "" {
		return false
	}
	switch kind {
	case CapabilityUsage:
		_, ok := UsageHandlers()[name]
		return ok
	case CapabilityBalance:
		_, ok := BalanceHandlers()[name]
		return ok
	case CapabilityModels:
		if name == AdapterOpenAICompatible {
			return true
		}
		_, ok := ModelsHandlers()[name]
		return ok
	}
	return false
}

// scriptAdapterAvailable reports whether a script adapter runtime is available.
// #54 ships the embedded goja child-process runtime with the binary, so a
// provider declaring the reserved "script" adapter lights up capability flags.
func scriptAdapterAvailable() bool { return true }

// capabilityAvailable reports whether a declaration resolves to an available
// adapter. planID selects a plan-level models endpoint when needed.
func capabilityAvailable(provider Provider, planID string, kind CapabilityKind, declaration CapabilityDeclaration) bool {
	if !declaration.Supported || declaration.Adapter == "" {
		return false
	}
	switch kind {
	case CapabilityUsage:
		if declaration.Adapter == AdapterScript {
			return scriptAdapterAvailable()
		}
		return HasBuiltinAdapter(kind, declaration.Adapter)
	case CapabilityBalance:
		if declaration.Adapter == AdapterScript {
			return scriptAdapterAvailable()
		}
		return HasBuiltinAdapter(kind, declaration.Adapter)
	case CapabilityModels:
		if planID != "" {
			if ResolveModelsAPIURL(provider, planID) == "" {
				return false
			}
			return HasBuiltinAdapter(kind, declaration.Adapter)
		}
		if declaration.Adapter == AdapterOpenAICompatible {
			if provider.ModelsAPIURL != "" {
				return true
			}
			for _, plan := range provider.Plans {
				if plan.ModelsAPIURL != "" {
					return true
				}
			}
			return false
		}
		if provider.ModelsAPIURL == "" {
			return false
		}
		return HasBuiltinAdapter(kind, declaration.Adapter)
	}
	return false
}

// SupportsUsageQuery derives the provider-level usage capability flag from its
// declarations and the registered adapters. It is true when the provider-level
// declaration resolves or any plan override does.
func SupportsUsageQuery(provider Provider) bool {
	return supportsCapability(provider, CapabilityUsage)
}

// SupportsBalanceQuery derives the provider-level balance capability flag.
func SupportsBalanceQuery(provider Provider) bool {
	return supportsCapability(provider, CapabilityBalance)
}

// SupportsModelsQuery derives the provider-level models capability flag.
func SupportsModelsQuery(provider Provider) bool {
	return supportsCapability(provider, CapabilityModels)
}

func supportsCapability(provider Provider, kind CapabilityKind) bool {
	if capabilityAvailable(provider, "", kind, provider.Capabilities.forKind(kind)) {
		return true
	}
	for _, plan := range provider.Plans {
		override := plan.Capabilities.forKind(kind)
		if override == nil {
			continue
		}
		if capabilityAvailable(provider, plan.ID, kind, *override) {
			return true
		}
	}
	return false
}
