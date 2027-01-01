// API client for the subscription, category and tag routes. Error bodies come
// straight from the server (the old stack surfaced {error} verbatim).

import type {
  Capabilities,
  CredentialField,
  Subscription,
  SubscriptionFormData,
  SubscriptionType,
  Tag,
  Provider,
  ProviderReference,
  EnrichedProvider,
  UnregisteredProviderName,
  ScriptDryRunInput,
  ScriptDryRunResult,
} from "./types";

/** ApiError carries the server's error message verbatim. */
export class ApiError extends Error {
  constructor(
    message: string,
    readonly status: number
  ) {
    super(message);
    this.name = "ApiError";
  }
}

interface ErrorBody {
  error?: string;
  subscriptions?: ProviderReference[];
  tools?: ProviderReference[];
}

async function parseError(
  res: Response
): Promise<{ message: string; body: ErrorBody | null }> {
  let message = `请求失败（${res.status}）`;
  let body: ErrorBody | null = null;
  try {
    body = (await res.json()) as ErrorBody;
    if (body?.error) message = body.error;
  } catch {
    // Non-JSON error bodies keep the status-based message.
  }
  return { message, body };
}

async function requestJSON<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(path, init);
  if (!res.ok) {
    const { message } = await parseError(res);
    throw new ApiError(message, res.status);
  }
  return (await res.json()) as T;
}

export function fetchSubscriptions(): Promise<Subscription[]> {
  return requestJSON<Subscription[]>("/api/subscriptions");
}

export function fetchCategories(): Promise<string[]> {
  return requestJSON<string[]>("/api/categories");
}

export function fetchTags(): Promise<Tag[]> {
  return requestJSON<Tag[]>("/api/tags");
}

export function fetchProviders(): Promise<Provider[]> {
  return requestJSON<Provider[]>("/api/providers");
}

/** fetchProviderRegistry reads /api/providers with its enriched counts/flags. */
export function fetchProviderRegistry(
  includeDeleted = false
): Promise<EnrichedProvider[]> {
  const path = includeDeleted
    ? "/api/providers?includeDeleted=1"
    : "/api/providers";
  return requestJSON<EnrichedProvider[]>(path);
}

/** fetchUnregisteredProviders reads custom provider names in use. */
export function fetchUnregisteredProviders(): Promise<
  UnregisteredProviderName[]
> {
  return requestJSON<UnregisteredProviderName[]>("/api/providers/unregistered");
}

export interface ProviderCreateInput {
  id: string;
  name: string;
  description?: string;
  website?: string;
  subscriptionTypes?: SubscriptionType[];
  credentialFields?: CredentialField[];
  capabilities?: Capabilities;
  modelsApiUrl?: string;
  script?: string;
  config?: Record<string, string>;
  scriptTimeoutSeconds?: number;
  scriptMemoryMiB?: number;
}

export interface ProviderUpdateInput {
  name?: string;
  description?: string;
  website?: string;
  enabled?: boolean;
  subscriptionTypes?: SubscriptionType[];
  credentialFields?: CredentialField[];
  capabilities?: Capabilities;
  modelsApiUrl?: string;
  script?: string;
  config?: Record<string, string>;
  scriptTimeoutSeconds?: number;
  scriptMemoryMiB?: number;
}

/** ProviderInUseError carries the records blocking a provider deletion. */
export class ProviderInUseError extends ApiError {
  readonly subscriptions: ProviderReference[];
  readonly tools: ProviderReference[];

  constructor(
    message: string,
    subscriptions: ProviderReference[],
    tools: ProviderReference[]
  ) {
    super(message, 409);
    this.name = "ProviderInUseError";
    this.subscriptions = subscriptions;
    this.tools = tools;
  }
}

/**
 * ProviderSubscriptionConflictError is raised when narrowing a provider's
 * subscription types would orphan existing subscriptions; it lists them.
 */
export class ProviderSubscriptionConflictError extends ApiError {
  readonly subscriptions: ProviderReference[];

  constructor(message: string, subscriptions: ProviderReference[]) {
    super(message, 409);
    this.name = "ProviderSubscriptionConflictError";
    this.subscriptions = subscriptions;
  }
}

export function createProvider(
  input: ProviderCreateInput
): Promise<EnrichedProvider> {
  return requestJSON<EnrichedProvider>("/api/providers", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(input),
  });
}

export async function updateProvider(
  id: string,
  updates: ProviderUpdateInput
): Promise<EnrichedProvider> {
  const res = await fetch(`/api/providers/${encodeURIComponent(id)}`, {
    method: "PUT",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(updates),
  });
  if (!res.ok) {
    const { message, body } = await parseError(res);
    if (body && Array.isArray(body.subscriptions)) {
      throw new ProviderSubscriptionConflictError(message, body.subscriptions);
    }
    throw new ApiError(message, res.status);
  }
  return (await res.json()) as EnrichedProvider;
}

/** dryRunProviderScript runs a saved provider script with temporary credentials (#54). */
export function dryRunProviderScript(
  id: string,
  input: ScriptDryRunInput
): Promise<ScriptDryRunResult> {
  return requestJSON<ScriptDryRunResult>(
    `/api/providers/${encodeURIComponent(id)}/script/dry-run`,
    {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(input),
    }
  );
}

/** dryRunUnsavedProviderScript runs an unsaved script with temporary credentials (#54). */
export function dryRunUnsavedProviderScript(
  input: ScriptDryRunInput
): Promise<ScriptDryRunResult> {
  return requestJSON<ScriptDryRunResult>("/api/providers/script/dry-run", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(input),
  });
}

export function restoreProvider(id: string): Promise<Provider> {
  return requestJSON<Provider>(
    `/api/providers/${encodeURIComponent(id)}/restore`,
    { method: "POST" }
  );
}

/**
 * deleteProvider removes an unreferenced provider. A referenced provider is
 * refused by the server (409); the error carries the referencing subscriptions
 * and tools so the page can list their names.
 */
export async function deleteProvider(
  id: string
): Promise<{ success: boolean }> {
  const res = await fetch(`/api/providers/${encodeURIComponent(id)}`, {
    method: "DELETE",
  });
  if (!res.ok) {
    const { message, body } = await parseError(res);
    if (
      body &&
      (Array.isArray(body.subscriptions) || Array.isArray(body.tools))
    ) {
      throw new ProviderInUseError(
        message,
        body.subscriptions ?? [],
        body.tools ?? []
      );
    }
    throw new ApiError(message, res.status);
  }
  return (await res.json()) as { success: boolean };
}

export function createSubscription(
  data: SubscriptionFormData
): Promise<Subscription> {
  return requestJSON<Subscription>("/api/subscriptions", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(data),
  });
}

export function updateSubscription(
  id: string,
  data: Partial<SubscriptionFormData>
): Promise<Subscription> {
  return requestJSON<Subscription>(`/api/subscriptions/${id}`, {
    method: "PUT",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(data),
  });
}

export function deleteSubscription(id: string): Promise<{ success: boolean }> {
  return requestJSON<{ success: boolean }>(`/api/subscriptions/${id}`, {
    method: "DELETE",
  });
}

export function createTopUp(
  subscriptionId: string,
  amount: number,
  occurredAt: string
): Promise<Subscription> {
  return requestJSON<Subscription>(
    `/api/subscriptions/${subscriptionId}/top-ups`,
    {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ amount, occurredAt }),
    }
  );
}

export function updateTopUp(
  subscriptionId: string,
  topUpId: string,
  amount: number,
  occurredAt: string
): Promise<Subscription> {
  return requestJSON<Subscription>(
    `/api/subscriptions/${subscriptionId}/top-ups/${topUpId}`,
    {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ amount, occurredAt }),
    }
  );
}

export function deleteTopUp(
  subscriptionId: string,
  topUpId: string
): Promise<Subscription> {
  return requestJSON<Subscription>(
    `/api/subscriptions/${subscriptionId}/top-ups/${topUpId}`,
    { method: "DELETE" }
  );
}

export function reorderSubscriptions(
  subscriptionIds: string[]
): Promise<Subscription[]> {
  return requestJSON<Subscription[]>("/api/subscriptions", {
    method: "PATCH",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ subscriptionIds }),
  });
}

/**
 * toggleScheduleExhausted marks one schedule available or exhausted
 * (POST /api/subscriptions/{id}/schedules/{scheduleId}/toggle). The route
 * answers the updated subscription, so the caller can replace its copy.
 */
export function toggleScheduleExhausted(
  subscriptionId: string,
  scheduleId: string,
  exhausted: boolean
): Promise<Subscription> {
  return requestJSON<Subscription>(
    `/api/subscriptions/${subscriptionId}/schedules/${scheduleId}/toggle`,
    {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ exhausted }),
    }
  );
}

export function renameTag(id: string, name: string): Promise<Tag> {
  return requestJSON<Tag>(`/api/tags/${id}`, {
    method: "PATCH",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ name }),
  });
}

export function deleteTag(id: string): Promise<{ tagId: string }> {
  return requestJSON<{ tagId: string }>(`/api/tags/${id}`, {
    method: "DELETE",
  });
}
