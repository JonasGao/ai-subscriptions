import {
  createEffect,
  createMemo,
  createSignal,
  For,
  Show,
  untrack,
  type Component,
} from "solid-js";
import { createDialogFocus } from "../lib/dialogFocus";
import {
  resolveCapability,
  resolveSubscriptionTypes,
} from "../subscriptions/capabilities";
import { resolveModelsRequireCredentials } from "../subscriptions/urls";
import { TagInput } from "./TagInput";
import { ResetScheduleConfig } from "./ResetScheduleConfig";
import {
  defaultCategories,
  type BillingCycle,
  type CredentialField,
  type Provider,
  type Subscription,
  type SubscriptionFormData,
  type SubscriptionStatus,
  type SubscriptionType,
  type Tag,
} from "../subscriptions/types";

interface SubscriptionFormProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  subscription?: Subscription | null;
  categories: string[];
  tags: Tag[];
  providers: Provider[];
  onSubmit: (data: SubscriptionFormData) => Promise<boolean> | boolean;
}

const emptyFormData = (category: string): SubscriptionFormData => ({
  name: "",
  category,
  provider: "other",
  providerCustom: "",
  subscriptionType: "recurring",
  billingCycle: "monthly",
  price: 0,
  startDate: "",
  renewalDate: "",
  status: "active",
  notes: "",
  credentials: {},
  balance: undefined,
  lowBalanceThreshold: undefined,
  resetSchedules: [],
  planId: undefined,
  tagNames: [],
});

/**
 * SubscriptionForm ports components/SubscriptionForm.tsx for the subscription
 * core: identity, category, provider/plan, type and billing cycle, dates,
 * balance fields, status, notes, tag input, and the provider credential area
 * with its "test connection" probe (POST /api/test-connection). Credentials
 * travel as plaintext fields in the submitted form data; the server encrypts
 * them on write.
 */
export const SubscriptionForm: Component<SubscriptionFormProps> = (props) => {
  const [formData, setFormData] = createSignal<SubscriptionFormData>(
    emptyFormData(defaultCategories[0])
  );
  const [pendingTagInput, setPendingTagInput] = createSignal("");
  const [submitting, setSubmitting] = createSignal(false);
  const [error, setError] = createSignal("");
  const [credentialsOpen, setCredentialsOpen] = createSignal(false);
  const dialogFocus = createDialogFocus(() => props.onOpenChange(false));
  const [testLoading, setTestLoading] = createSignal(false);
  const [testResult, setTestResult] = createSignal<{
    ok: boolean;
    message: string;
  } | null>(null);

  const categories = createMemo(() =>
    props.categories.length ? props.categories : defaultCategories
  );
  const providers = createMemo<Provider[]>(() => props.providers);
  // Disabled providers are hidden from new subscriptions; when editing, the
  // subscription's current provider stays selectable even if it was disabled.
  const selectableProviders = createMemo<Provider[]>(() => {
    const editing = props.subscription !== undefined;
    return providers().filter(
      (provider) =>
        provider.enabled !== false ||
        (editing && provider.id === formData().provider)
    );
  });
  const defaultProvider = () => {
    const other = providers().find((provider) => provider.id === "other");
    if (!other || other.enabled !== false) return "other";
    return (
      providers().find((provider) => provider.enabled !== false)?.id ?? "other"
    );
  };
  // Keep the select's DOM value in sync when provider options update, so an
  // edited subscription's disabled provider stays selected.
  let providerSelect: HTMLSelectElement | undefined;
  createEffect(() => {
    const current = formData().provider;
    selectableProviders();
    if (
      providerSelect &&
      Array.from(providerSelect.options).some(
        (option) => option.value === current
      )
    ) {
      providerSelect.value = current;
    }
  });
  const providerConfig = createMemo(() =>
    providers().find((provider) => provider.id === formData().provider)
  );
  const plans = createMemo(() => providerConfig()?.plans ?? []);
  const showPlanSelector = createMemo(
    () => formData().subscriptionType === "recurring" && plans().length > 1
  );
  const isRecurring = createMemo(
    () => formData().subscriptionType === "recurring"
  );
  const hasPersistedOneTimeTopUps = createMemo(
    () => props.subscription?.subscriptionType === "one-time" && !isRecurring()
  );
  const billingCycle = createMemo(() => formData().billingCycle ?? "monthly");
  const showCustomProvider = createMemo(() => formData().provider === "other");
  const credentialFields = createMemo<CredentialField[]>(
    () => providerConfig()?.credentialFields ?? []
  );
  const supportedSubscriptionTypes = createMemo(() =>
    resolveSubscriptionTypes(providerConfig())
  );
  // Keep the selected type inside the provider's declaration; switching to a
  // provider (or async catalogue arrival) with a narrower declaration falls
  // back to the first declared type.
  createEffect(() => {
    const allowed = supportedSubscriptionTypes();
    if (!allowed.includes(formData().subscriptionType)) {
      patch({ subscriptionType: allowed[0], planId: undefined });
    }
  });
  // The credential section follows capability declarations: usage for
  // recurring subscriptions, balance for one-time ones, plus model queries
  // when credentials are required. Built-ins without declarations hide it.
  const hasQuerySupport = createMemo(() => {
    const provider = providerConfig();
    if (!provider) return false;
    const planId = formData().planId;
    if (formData().subscriptionType === "one-time") {
      if (resolveCapability(provider, planId, "balance")) return true;
    } else if (resolveCapability(provider, planId, "usage")) {
      return true;
    }
    return (
      resolveCapability(provider, planId, "models") &&
      resolveModelsRequireCredentials(provider, planId)
    );
  });
  const showCredentials = createMemo(
    () => hasQuerySupport() && credentialFields().length > 0
  );
  const canTestConnection = createMemo(() => {
    const provider = providerConfig();
    if (!provider) return false;
    const planId = formData().planId;
    return (
      resolveCapability(provider, planId, "usage") ||
      resolveCapability(provider, planId, "balance")
    );
  });
  const hasExistingCredentials = createMemo(
    () => props.subscription?.hasCredentials === true
  );

  // Editing pins the form to the subscription; opening fresh resets it. The
  // pending tag text resets in both cases so a stale value cannot leak into
  // the next save.
  createEffect(() => {
    const subscription = props.subscription;
    setPendingTagInput("");
    setError("");
    setTestResult(null);
    // Old form auto-expands the credential section when the edited subscription
    // has none, so an expired/missing key can be entered immediately.
    setCredentialsOpen(!subscription || subscription.hasCredentials !== true);
    // Only the edited subscription drives the reset. Reading categories/tags
    // untracked keeps a background catalogue refresh from wiping the user's
    // half-filled form.
    untrack(() => {
      if (!subscription) {
        setFormData({
          ...emptyFormData(categories()[0] ?? defaultCategories[0]),
          provider: defaultProvider(),
        });
        return;
      }
      setFormData({
        name: subscription.name,
        category: subscription.category,
        provider: subscription.provider || "other",
        providerCustom: subscription.providerCustom || "",
        subscriptionType: subscription.subscriptionType || "recurring",
        billingCycle: subscription.billingCycle || "monthly",
        price: subscription.price,
        startDate: subscription.startDate || "",
        renewalDate: subscription.renewalDate || "",
        status: subscription.status,
        notes: subscription.notes || "",
        // Existing credentials never travel back to the client; an empty
        // object means "leave the stored blob alone" on update.
        credentials: {},
        balance: subscription.balance,
        lowBalanceThreshold: subscription.lowBalanceThreshold,
        resetSchedules: subscription.resetSchedules || [],
        planId: subscription.planId,
        tagNames: (subscription.tagIds ?? [])
          .map((tagId) => props.tags.find((tag) => tag.id === tagId)?.name)
          .filter((name): name is string => Boolean(name)),
      });
    });
  });

  function patch(values: Partial<SubscriptionFormData>) {
    setFormData((previous) => ({ ...previous, ...values }));
  }

  const missingRequiredCredentials = () => {
    if (!showCredentials() || hasExistingCredentials()) return [];
    const values = formData().credentials ?? {};
    return credentialFields().filter(
      (field) => field.required === true && !(values[field.key] ?? "").trim()
    );
  };

  const handleSubmit = async (event: SubmitEvent) => {
    event.preventDefault();
    const missing = missingRequiredCredentials();
    if (missing.length > 0) {
      setError(
        `请填写必填凭据：${missing.map((field) => field.label).join("、")}`
      );
      return;
    }
    const pending = pendingTagInput().trim();
    const payload: SubscriptionFormData = {
      ...formData(),
      tagNames: pending
        ? Array.from(new Set([...(formData().tagNames ?? []), pending]))
        : formData().tagNames,
      // The old form sends an explicit null for a cleared threshold, which the
      // route normalizes to "overwrite with no value".
      lowBalanceThreshold: formData().lowBalanceThreshold ?? null,
    };

    setSubmitting(true);
    setError("");
    try {
      const saved = await props.onSubmit(payload);
      if (saved) props.onOpenChange(false);
    } catch (submitError) {
      setError(submitError instanceof Error ? submitError.message : "保存失败");
    } finally {
      setSubmitting(false);
    }
  };

  const handleCredentialChange = (key: string, value: string) => {
    patch({
      credentials: { ...(formData().credentials ?? {}), [key]: value },
    });
    setTestResult(null);
  };

  // Ports the old form's probe: plan-aware for multi-plan providers, sending
  // the single implicit plan when the provider has exactly one.
  const handleTestConnection = async () => {
    const credentials = formData().credentials ?? {};
    if (!formData().provider || Object.keys(credentials).length === 0) return;

    setTestLoading(true);
    setTestResult(null);
    const effectivePlanId =
      formData().planId || (plans().length === 1 ? plans()[0].id : undefined);
    try {
      const res = await fetch("/api/test-connection", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          provider: formData().provider,
          planId: effectivePlanId,
          credentials,
        }),
      });
      const data = (await res.json()) as {
        ok?: boolean;
        message?: string;
        error?: string;
      };
      setTestResult({
        ok: data.ok ?? false,
        message: data.message || data.error || "未知错误",
      });
    } catch {
      setTestResult({ ok: false, message: "网络请求失败" });
    } finally {
      setTestLoading(false);
    }
  };

  return (
    <div class="dialog-backdrop" role="presentation">
      <div
        class="dialog"
        role="dialog"
        aria-modal="true"
        aria-label={props.subscription ? "编辑订阅" : "添加订阅"}
        tabindex="-1"
        ref={dialogFocus.ref}
        onKeyDown={dialogFocus.onKeyDown}
      >
        <h2>{props.subscription ? "编辑订阅" : "添加订阅"}</h2>
        <form onSubmit={handleSubmit} autocomplete="off">
          <div class="form-grid">
            <label for="name">
              <span>名称 *</span>
              <input
                id="name"
                value={formData().name}
                onInput={(event) => patch({ name: event.currentTarget.value })}
                placeholder="输入订阅名称"
                required
              />
            </label>

            <label for="category">
              <span>分类 *</span>
              <select
                id="category"
                value={formData().category}
                onChange={(event) =>
                  patch({ category: event.currentTarget.value })
                }
              >
                <For each={categories()}>
                  {(category) => <option value={category}>{category}</option>}
                </For>
              </select>
            </label>

            <label for="provider">
              <span>提供商 *</span>
              <select
                id="provider"
                ref={providerSelect}
                value={formData().provider}
                onChange={(event) =>
                  patch({
                    provider: event.currentTarget.value,
                    planId: undefined,
                  })
                }
              >
                <For each={selectableProviders()}>
                  {(provider) => (
                    <option value={provider.id}>{provider.name}</option>
                  )}
                </For>
                <Show when={!selectableProviders().length}>
                  <option value="other">其他</option>
                </Show>
              </select>
            </label>

            <Show when={showCustomProvider()}>
              <label for="providerCustom">
                <span>未注册的提供商名称 *</span>
                <input
                  id="providerCustom"
                  value={formData().providerCustom ?? ""}
                  onInput={(event) =>
                    patch({ providerCustom: event.currentTarget.value })
                  }
                  placeholder="输入未注册的提供商名称"
                />
              </label>
            </Show>

            <Show when={showPlanSelector()}>
              <label for="planId">
                <span>方案 *</span>
                <select
                  id="planId"
                  value={formData().planId ?? ""}
                  onChange={(event) =>
                    patch({ planId: event.currentTarget.value || undefined })
                  }
                >
                  <option value="">选择方案</option>
                  <For each={plans()}>
                    {(plan) => <option value={plan.id}>{plan.name}</option>}
                  </For>
                </select>
              </label>
            </Show>

            <label for="subscriptionType">
              <span>订阅类型 *</span>
              <select
                id="subscriptionType"
                value={formData().subscriptionType}
                onChange={(event) =>
                  patch({
                    subscriptionType: event.currentTarget
                      .value as SubscriptionType,
                    planId: undefined,
                  })
                }
              >
                <For each={supportedSubscriptionTypes()}>
                  {(type) => (
                    <option value={type}>
                      {type === "recurring" ? "周期性" : "一次性"}
                    </option>
                  )}
                </For>
              </select>
            </label>

            <Show when={isRecurring()}>
              <label for="billingCycle">
                <span>计费周期 *</span>
                <select
                  id="billingCycle"
                  value={billingCycle()}
                  onChange={(event) =>
                    patch({
                      billingCycle: event.currentTarget.value as BillingCycle,
                    })
                  }
                >
                  <option value="monthly">月度</option>
                  <option value="yearly">年度</option>
                </select>
              </label>
            </Show>

            <label for="status">
              <span>状态</span>
              <select
                id="status"
                value={formData().status}
                onChange={(event) =>
                  patch({
                    status: event.currentTarget.value as SubscriptionStatus,
                  })
                }
              >
                <option value="active">活跃</option>
                <option value="paused">暂停</option>
                <option value="cancelled">已取消</option>
              </select>
            </label>

            <label for="price">
              <span>
                {isRecurring()
                  ? billingCycle() === "yearly"
                    ? "价格 (¥/年) *"
                    : "价格 (¥/月) *"
                  : hasPersistedOneTimeTopUps()
                    ? "累计充值 (¥)"
                    : "充值金额 (¥) *"}
              </span>
              <input
                id="price"
                type="number"
                step="0.01"
                min="0"
                value={formData().price}
                readOnly={hasPersistedOneTimeTopUps()}
                onInput={(event) =>
                  patch({ price: parseFloat(event.currentTarget.value) || 0 })
                }
                placeholder="0.00"
                required
              />
              <Show when={hasPersistedOneTimeTopUps()}>
                <small>累计充值额由充值记录计算</small>
              </Show>
            </label>

            <Show when={!isRecurring()}>
              <label for="balance">
                <span>余额 (¥)</span>
                <input
                  id="balance"
                  type="number"
                  step="0.01"
                  min="0"
                  value={formData().balance ?? ""}
                  onInput={(event) => {
                    const raw = event.currentTarget.value;
                    patch({ balance: raw ? parseFloat(raw) : undefined });
                  }}
                  placeholder="手动输入余额"
                />
              </label>

              <label for="lowBalanceThreshold">
                <span>低余额阈值 (¥)</span>
                <input
                  id="lowBalanceThreshold"
                  type="number"
                  step="0.01"
                  min="0"
                  value={formData().lowBalanceThreshold ?? ""}
                  onInput={(event) => {
                    const raw = event.currentTarget.value;
                    if (!raw) {
                      patch({ lowBalanceThreshold: undefined });
                      return;
                    }
                    const parsed = parseFloat(raw);
                    if (!Number.isNaN(parsed) && parsed >= 0) {
                      patch({ lowBalanceThreshold: parsed });
                    }
                  }}
                  placeholder="留空使用全局默认阈值"
                />
              </label>
            </Show>

            <Show when={isRecurring()}>
              <label for="startDate">
                <span>开始日期 *</span>
                <input
                  id="startDate"
                  type="date"
                  value={formData().startDate ?? ""}
                  onInput={(event) =>
                    patch({ startDate: event.currentTarget.value })
                  }
                  required
                />
              </label>

              <label for="renewalDate">
                <span>续费日期 *</span>
                <input
                  id="renewalDate"
                  type="date"
                  value={formData().renewalDate ?? ""}
                  onInput={(event) =>
                    patch({ renewalDate: event.currentTarget.value })
                  }
                  required
                />
              </label>
            </Show>

            <Show when={isRecurring()}>
              <div class="form-field-wide">
                <ResetScheduleConfig
                  schedules={formData().resetSchedules ?? []}
                  onChange={(resetSchedules) => patch({ resetSchedules })}
                />
              </div>
            </Show>

            <div class="form-field-wide">
              <div class="form-label-row">
                <label for="subscription-tags">标签</label>
                <span class="form-hint">
                  {(formData().tagNames ?? []).length}/20
                </span>
              </div>
              <TagInput
                tags={props.tags}
                value={formData().tagNames ?? []}
                onChange={(tagNames) => patch({ tagNames })}
                onPendingChange={setPendingTagInput}
                disabled={submitting()}
              />
            </div>

            <Show when={showCredentials()}>
              <div class="form-field-wide credentials-section">
                <button
                  type="button"
                  class="credentials-toggle"
                  aria-expanded={credentialsOpen()}
                  onClick={() => setCredentialsOpen((open) => !open)}
                >
                  <span aria-hidden="true">
                    {credentialsOpen() ? "▾" : "▸"}
                  </span>
                  认证凭据
                  <Show when={hasExistingCredentials()}>
                    <span class="credentials-configured">已配置</span>
                  </Show>
                </button>
                <Show when={credentialsOpen()}>
                  <div class="credentials-fields">
                    <For each={credentialFields()}>
                      {(field) => (
                        <label for={`cred-${field.key}`}>
                          <span>{field.label}</span>
                          <input
                            id={`cred-${field.key}`}
                            type={
                              field.type === "password" ? "password" : "text"
                            }
                            value={formData().credentials?.[field.key] ?? ""}
                            onInput={(event) =>
                              handleCredentialChange(
                                field.key,
                                event.currentTarget.value
                              )
                            }
                            placeholder={
                              hasExistingCredentials()
                                ? "已配置，留空保持不变"
                                : `输入 ${field.label}`
                            }
                            required={
                              field.required === true &&
                              !hasExistingCredentials()
                            }
                            aria-required={field.required === true}
                          />
                        </label>
                      )}
                    </For>
                    <Show when={canTestConnection()}>
                      <div class="credentials-test-row">
                        <button
                          type="button"
                          class="credentials-test-button"
                          onClick={handleTestConnection}
                          disabled={testLoading()}
                        >
                          {testLoading() ? "测试中..." : "测试连接"}
                        </button>
                        <Show when={testResult()}>
                          {(result) => (
                            <span
                              class="credential-test-result"
                              classList={{
                                "credential-test-ok": result().ok,
                                "credential-test-error": !result().ok,
                              }}
                              role="status"
                            >
                              {result().message}
                            </span>
                          )}
                        </Show>
                      </div>
                    </Show>
                  </div>
                </Show>
              </div>
            </Show>

            <label for="notes" class="form-field-wide">
              <span>备注</span>
              <input
                id="notes"
                value={formData().notes ?? ""}
                onInput={(event) => patch({ notes: event.currentTarget.value })}
                placeholder="可选备注信息"
              />
            </label>
          </div>

          <Show when={error()}>
            <p class="form-error" role="alert">
              {error()}
            </p>
          </Show>

          <div class="form-actions">
            <button
              type="button"
              class="ghost"
              onClick={() => props.onOpenChange(false)}
              disabled={submitting()}
            >
              取消
            </button>
            <button type="submit" disabled={submitting()}>
              {props.subscription ? "保存" : "添加"}
            </button>
          </div>
        </form>
      </div>
    </div>
  );
};
