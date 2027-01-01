// Shared provider-select helpers for subscription and tool forms (#52): the
// option list hides disabled providers, new records fall back to an enabled
// provider, and the select's DOM value is re-synced when options load async.

import { createEffect } from "solid-js";

export interface ProviderOption {
  id: string;
  name: string;
  enabled?: boolean;
}

/** Providers selectable in a form, keeping the edited record's provider. */
export function selectProviderOptions<T extends ProviderOption>(
  providers: readonly T[],
  currentProvider: string,
  editing: boolean
): T[] {
  return providers.filter(
    (provider) =>
      provider.enabled !== false || (editing && provider.id === currentProvider)
  );
}

/** Default provider id for a new record: "other" unless disabled. */
export function defaultProviderID(
  providers: readonly ProviderOption[]
): string {
  const other = providers.find((provider) => provider.id === "other");
  if (!other || other.enabled !== false) return "other";
  return (
    providers.find((provider) => provider.enabled !== false)?.id ?? "other"
  );
}

/**
 * Returns a ref callback that keeps the provider select's DOM value in sync
 * when the async provider options arrive or change.
 */
export function createProviderSelectRef(
  currentProvider: () => string,
  options: () => unknown
): (element: HTMLSelectElement) => void {
  let select: HTMLSelectElement | undefined;
  createEffect(() => {
    const current = currentProvider();
    options();
    if (
      select &&
      Array.from(select.options).some((option) => option.value === current)
    ) {
      select.value = current;
    }
  });
  return (element) => {
    select = element;
  };
}
