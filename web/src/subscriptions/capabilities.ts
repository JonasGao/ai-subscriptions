// Declaration-driven capability resolution (#53, ADR-0020). Forms and cards
// decide which queries a subscription offers from the provider's capability
// declarations (and plan overrides), never from endpoint URL presence.

import type { Provider, QueryCapability } from "./types";

const PROVIDER_FLAGS: Record<
  QueryCapability,
  "supportsUsageQuery" | "supportsBalanceQuery" | "supportsModelsQuery"
> = {
  usage: "supportsUsageQuery",
  balance: "supportsBalanceQuery",
  models: "supportsModelsQuery",
};

function providerFlag(
  provider: Provider,
  capability: QueryCapability
): boolean | undefined {
  return provider[PROVIDER_FLAGS[capability]];
}

/** Whether the provider itself declares (and can execute) a capability. */
export function providerCapabilitySupported(
  provider: Provider | undefined,
  capability: QueryCapability
): boolean {
  if (!provider) return false;
  const flag = providerFlag(provider, capability);
  if (flag !== undefined) return flag;
  return provider.capabilities?.[capability]?.supported === true;
}

/**
 * Resolve whether a capability is available for a provider/plan. The provider
 * flag reflects declaration + adapter availability; a plan-level override
 * (for built-in adapters) can narrow or re-enable it for that plan.
 */
export function resolveCapability(
  provider: Provider | undefined,
  planId: string | undefined,
  capability: QueryCapability
): boolean {
  if (!provider) return false;
  const flag = providerFlag(provider, capability);
  if (flag === false) {
    // A plan override only wins when the provider declares some usable
    // adapter for the capability (the server flag already folds plan
    // overrides in).
    return false;
  }
  const plan = planId
    ? provider.plans?.find((item) => item.id === planId)
    : undefined;
  const override = plan?.capabilities?.[capability];
  if (override) return override.supported;
  if (flag === true) return true;
  return provider.capabilities?.[capability]?.supported === true;
}

/** Declared subscription types with the built-in default of both. */
export function resolveSubscriptionTypes(
  provider: Provider | undefined
): Array<"recurring" | "one-time"> {
  const declared = provider?.subscriptionTypes;
  if (declared && declared.length > 0) return declared;
  return ["recurring", "one-time"];
}
