// ProvidersPage: provider management (#52, #54) over the provider directory
// (#43). Identity, capability badges, plans and the unregistered-name
// section come from /api/providers?includeDeleted=1 and
// /api/providers/unregistered; management mutations go to the #52 endpoints.

import { createSignal, For, onMount, Show, type Component } from "solid-js";
import { CloseIcon } from "../components/icons.tsx";
import { MainPageShell } from "../components/MainPageShell";
import { createDialogFocus } from "../lib/dialogFocus";
import {
  createProvider,
  deleteProvider,
  dryRunProviderScript,
  dryRunUnsavedProviderScript,
  fetchProviderRegistry,
  fetchUnregisteredProviders,
  ProviderInUseError,
  ProviderSubscriptionConflictError,
  restoreProvider,
  updateProvider,
} from "../subscriptions/api";
import { resolveSubscriptionTypes } from "../subscriptions/capabilities";
import type {
  Capabilities,
  CredentialField,
  EnrichedProvider,
  PlanDefinition,
  ProviderReference,
  ScriptKind,
  SubscriptionType,
  UnregisteredProviderName,
} from "../subscriptions/types";

const SUBSCRIPTION_TYPE_LABELS: Record<SubscriptionType, string> = {
  recurring: "周期性",
  "one-time": "一次性",
};

const ALL_SUBSCRIPTION_TYPES: SubscriptionType[] = ["recurring", "one-time"];

/**
 * SCRIPT_TEMPLATE is the built-in login-then-fetch script example (#54): it
 * logs in, reads the set-cookie headers (lowercase keys, array values), joins
 * them into a cookie header and queries usage or balance with that cookie.
 */
export const SCRIPT_TEMPLATE = `// 脚本求值结果必须是一个函数：(http, kind, subscription, provider) => result。
// 脚本只能使用 JS 内建对象和注入的 http.request，不能访问文件、环境变量或第三方依赖。
// http.request 不会自动跟随重定向（3xx 原样返回）；cookie 需要自己从响应的
// set-cookie 读取（键为小写，值是数组），并在后续请求的 headers.cookie 里带回。
(http, kind, subscription, provider) => {
  const baseUrl = (provider.config && provider.config.baseUrl) || provider.website;
  if (!baseUrl) {
    throw new Error("请在提供商配置中填写 baseUrl（站点地址）");
  }
  const root = baseUrl.replace(/\/$/, "");

  // 1. 登录：从 set-cookie 读取 cookie 并在后续请求带回。
  const login = http.request({
    method: "POST",
    url: root + "/api/login",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({
      username: subscription.credentials.username,
      password: subscription.credentials.password,
    }),
  });
  if (login.status < 200 || login.status >= 300) {
    throw new Error("登录失败，状态码 " + login.status);
  }
  const cookieItems = login.headers["set-cookie"] || [];
  if (cookieItems.length === 0) {
    throw new Error("登录响应没有返回 set-cookie");
  }
  const cookieHeader = cookieItems.map((item) => item.split(";")[0]).join("; ");

  // 2. 带上 cookie 取数；遇到 3xx 不会自动跟随，需要时自己再发请求。
  if (kind === "usage") {
    const response = http.request({
      method: "GET",
      url: root + "/api/usage",
      headers: { cookie: cookieHeader },
    });
    if (response.status < 200 || response.status >= 300) {
      throw new Error("用量查询失败，状态码 " + response.status);
    }
    const data = JSON.parse(response.body);
    return {
      fiveHour: {
        limit: String(data.limit),
        used: String(data.used),
        remaining: String(data.limit - data.used),
        resetTime: data.resetTime || null,
      },
      weekly: null,
      monthly: null,
    };
  }

  const response = http.request({
    method: "GET",
    url: root + "/api/balance",
    headers: { cookie: cookieHeader },
  });
  if (response.status < 200 || response.status >= 300) {
    throw new Error("余额查询失败，状态码 " + response.status);
  }
  const data = JSON.parse(response.body);
  return {
    isAvailable: true,
    balanceInfos: [
      {
        currency: data.currency || "USD",
        available: String(data.available),
        total: null,
        toppedUp: null,
        granted: null,
        used: null,
        frozen: null,
      },
    ],
  };
}`;

/** UrlRow renders one labelled external link, or nothing when absent. */
const UrlRow: Component<{ label: string; url?: string }> = (props) => (
  <Show when={props.url}>
    <p class="provider-url">
      <span class="provider-url-label">{props.label}：</span>
      <a href={props.url} target="_blank" rel="noopener noreferrer">
        {props.url}
      </a>
    </p>
  </Show>
);

const CredentialFields: Component<{ fields: CredentialField[] }> = (props) => (
  <Show when={props.fields.length > 0}>
    <div class="provider-fields">
      <h4>凭据字段</h4>
      <div class="provider-field-list">
        <For each={props.fields}>
          {(field) => (
            <span class="provider-field">
              {field.label}（{field.key} ·{" "}
              {field.type === "password" ? "密码" : "文本"}
              {field.required ? " · 必填" : ""}）
            </span>
          )}
        </For>
      </div>
    </div>
  </Show>
);

const Plans: Component<{ plans: PlanDefinition[] }> = (props) => (
  <Show when={props.plans.length > 0}>
    <div class="provider-plans">
      <h4>订阅方案</h4>
      <div class="provider-plan-list">
        <For each={props.plans}>
          {(plan) => (
            <div class="provider-plan">
              <span class="provider-plan-name">{plan.name}</span>
              <span class="provider-plan-separator">·</span>
              <span>{plan.id}</span>
              <UrlRow label="用量查询 API" url={plan.usageApiUrl} />
              <UrlRow label="模型查询 API" url={plan.modelsApiUrl} />
            </div>
          )}
        </For>
      </div>
    </div>
  </Show>
);

interface ProviderCardProps {
  provider: EnrichedProvider;
  onEdit: (provider: EnrichedProvider) => void;
  onToggle: (provider: EnrichedProvider) => void;
  onDelete: (provider: EnrichedProvider) => void;
  onRestore: (provider: EnrichedProvider) => void;
}

const ProviderCard: Component<ProviderCardProps> = (props) => (
  <article class="provider-card">
    <header class="provider-card-header">
      <div class="provider-title-row">
        <h3>{props.provider.name}</h3>
        <span class="provider-id">{props.provider.id}</span>
        <span class="provider-badge provider-badge-outline">
          {props.provider.isBuiltin ? "内置提供商" : "自定义提供商"}
        </span>
        <Show when={props.provider.deleted}>
          <span class="provider-badge provider-badge-danger">已删除</span>
        </Show>
        <Show
          when={!props.provider.deleted && props.provider.enabled === false}
        >
          <span class="provider-badge provider-badge-warn">已停用</span>
        </Show>
        <Show when={props.provider.supportsBalanceQuery}>
          <span class="provider-badge provider-badge-success">
            支持余额查询
          </span>
        </Show>
        <Show when={props.provider.supportsUsageQuery}>
          <span class="provider-badge provider-badge-secondary">
            支持用量查询
          </span>
        </Show>
        <Show when={props.provider.supportsModelsQuery}>
          <span class="provider-badge provider-badge-outline">
            支持模型查询
          </span>
        </Show>
      </div>
      <Show when={props.provider.description}>
        <p class="provider-description">{props.provider.description}</p>
      </Show>
    </header>

    <p class="provider-meta">
      {props.provider.subscriptionCount} 个订阅 · {props.provider.toolCount}{" "}
      个工具
    </p>
    <p class="provider-types">
      订阅类型：
      {resolveSubscriptionTypes(props.provider)
        .map((type) => SUBSCRIPTION_TYPE_LABELS[type] ?? type)
        .join("、")}
    </p>

    <Show when={props.provider.website}>
      <p class="provider-url provider-website">
        <a
          href={props.provider.website}
          target="_blank"
          rel="noopener noreferrer"
        >
          {props.provider.website}
        </a>
      </p>
    </Show>

    <UrlRow label="余额查询 API" url={props.provider.balanceApiUrl} />
    <UrlRow label="用量查询 API" url={props.provider.usageApiUrl} />
    <UrlRow label="模型查询 API" url={props.provider.modelsApiUrl} />

    <Show when={props.provider.isBuiltin}>
      <p class="provider-readonly-note">
        凭据字段、订阅方案和查询能力由内置实现定义，只读展示。
      </p>
    </Show>

    <CredentialFields fields={props.provider.credentialFields ?? []} />
    <Plans plans={props.provider.plans ?? []} />

    <div class="provider-card-actions">
      <Show when={!props.provider.deleted}>
        <button
          type="button"
          class="ghost"
          onClick={() => props.onEdit(props.provider)}
        >
          编辑
        </button>
        <button
          type="button"
          class="ghost"
          onClick={() => props.onToggle(props.provider)}
        >
          {props.provider.enabled === false ? "启用" : "停用"}
        </button>
        <button
          type="button"
          class="danger"
          onClick={() => props.onDelete(props.provider)}
        >
          删除
        </button>
      </Show>
      <Show when={props.provider.isBuiltin}>
        <button
          type="button"
          class="ghost"
          onClick={() => props.onRestore(props.provider)}
        >
          恢复默认
        </button>
      </Show>
    </div>
  </article>
);

interface ProviderFormValues {
  id: string;
  name: string;
  description: string;
  website: string;
  subscriptionTypes: SubscriptionType[];
  credentialFields?: CredentialField[];
  capabilities?: Capabilities;
  modelsApiUrl?: string;
  script?: string;
  config?: Record<string, string>;
  scriptTimeoutSeconds?: number;
  scriptMemoryMiB?: number;
}

interface ProviderFormDialogProps {
  mode: "create" | "edit";
  provider?: EnrichedProvider;
  initialName?: string;
  onClose: () => void;
  onSubmit: (values: ProviderFormValues) => Promise<void>;
}

const ProviderFormDialog: Component<ProviderFormDialogProps> = (props) => {
  // Capture the initial props once: the dialog is mounted per open and the
  // parent passes them through a <Show> accessor that goes stale on close.
  const mode = props.mode;
  const editingProvider = props.provider;
  const initialName = props.initialName;
  const isBuiltin = () =>
    mode === "edit" && editingProvider?.isBuiltin === true;
  const [formID, setFormID] = createSignal("");
  const [formName, setFormName] = createSignal(
    mode === "edit" ? (editingProvider?.name ?? "") : (initialName ?? "")
  );
  const [formDescription, setFormDescription] = createSignal(
    editingProvider?.description ?? ""
  );
  const [formWebsite, setFormWebsite] = createSignal(
    editingProvider?.website ?? ""
  );
  const [formSubscriptionTypes, setFormSubscriptionTypes] = createSignal<
    SubscriptionType[]
  >(
    mode === "edit"
      ? resolveSubscriptionTypes(editingProvider)
      : [...ALL_SUBSCRIPTION_TYPES]
  );
  const [formCredentialFields, setFormCredentialFields] = createSignal<
    CredentialField[]
  >(
    (editingProvider?.credentialFields ?? []).map((field) => ({
      ...field,
      required: field.required === true,
    }))
  );
  const [formModelsApiUrl, setFormModelsApiUrl] = createSignal(
    mode === "edit" && !isBuiltin() ? (editingProvider?.modelsApiUrl ?? "") : ""
  );
  const [formUsageSupported, setFormUsageSupported] = createSignal(
    mode === "edit" && !isBuiltin()
      ? editingProvider?.capabilities?.usage?.supported === true
      : false
  );
  const [formBalanceSupported, setFormBalanceSupported] = createSignal(
    mode === "edit" && !isBuiltin()
      ? editingProvider?.capabilities?.balance?.supported === true
      : false
  );
  const [formScript, setFormScript] = createSignal(
    mode === "edit" && !isBuiltin() ? (editingProvider?.script ?? "") : ""
  );
  const [formConfig, setFormConfig] = createSignal<
    { key: string; value: string }[]
  >(
    Object.entries(editingProvider?.config ?? {}).map(([key, value]) => ({
      key,
      value,
    }))
  );
  const [formScriptTimeout, setFormScriptTimeout] = createSignal(
    editingProvider?.scriptTimeoutSeconds
      ? String(editingProvider.scriptTimeoutSeconds)
      : ""
  );
  const [formScriptMemory, setFormScriptMemory] = createSignal(
    editingProvider?.scriptMemoryMiB
      ? String(editingProvider.scriptMemoryMiB)
      : ""
  );
  const [dryRunKind, setDryRunKind] = createSignal<ScriptKind>(
    editingProvider?.capabilities?.usage?.supported === true
      ? "usage"
      : editingProvider?.capabilities?.balance?.supported === true
        ? "balance"
        : "usage"
  );
  const [dryRunCredentials, setDryRunCredentials] = createSignal<
    Record<string, string>
  >({});
  const [dryRunRunning, setDryRunRunning] = createSignal(false);
  const [dryRunResult, setDryRunResult] = createSignal<string | null>(null);
  const [dryRunError, setDryRunError] = createSignal<string | null>(null);
  const [dryRunLogs, setDryRunLogs] = createSignal<string[]>([]);
  const [error, setError] = createSignal<string | null>(null);
  const [submitting, setSubmitting] = createSignal(false);
  let dryRunVersion = 0;

  const dialogFocus = createDialogFocus(() => props.onClose());

  const toggleSubscriptionType = (type: SubscriptionType, checked: boolean) => {
    setFormSubscriptionTypes((previous) =>
      checked
        ? previous.includes(type)
          ? previous
          : [...previous, type]
        : previous.filter((item) => item !== type)
    );
  };

  const updateCredentialField = (
    index: number,
    patchField: Partial<CredentialField>
  ) => {
    setFormCredentialFields((previous) =>
      previous.map((field, position) =>
        position === index ? { ...field, ...patchField } : field
      )
    );
  };

  const addCredentialField = () => {
    setFormCredentialFields((previous) => [
      ...previous,
      { key: "", label: "", type: "text", required: false },
    ]);
  };

  const removeCredentialField = (index: number) => {
    setFormCredentialFields((previous) =>
      previous.filter((_, position) => position !== index)
    );
  };

  const updateConfigEntry = (
    index: number,
    patch: Partial<{ key: string; value: string }>
  ) => {
    clearDryRunOutput();
    setFormConfig((previous) =>
      previous.map((entry, position) =>
        position === index ? { ...entry, ...patch } : entry
      )
    );
  };

  const addConfigEntry = () => {
    clearDryRunOutput();
    setFormConfig((previous) => [...previous, { key: "", value: "" }]);
  };

  const removeConfigEntry = (index: number) => {
    clearDryRunOutput();
    setFormConfig((previous) =>
      previous.filter((_, position) => position !== index)
    );
  };

  const collectConfig = (): Record<string, string> => {
    const config: Record<string, string> = {};
    for (const entry of formConfig()) {
      const key = entry.key.trim();
      if (key) config[key] = entry.value;
    }
    return config;
  };

  const parseOptionalPositiveInt = (
    value: string
  ): number | null | undefined => {
    const trimmed = value.trim();
    if (trimmed === "") return undefined;
    const parsed = Number(trimmed);
    if (!Number.isInteger(parsed) || parsed <= 0) return null;
    return parsed;
  };

  const clearDryRunOutput = () => {
    dryRunVersion += 1;
    setDryRunResult(null);
    setDryRunError(null);
    setDryRunLogs([]);
    setDryRunRunning(false);
  };

  const updateScript = (value: string) => {
    setFormScript(value);
    clearDryRunOutput();
  };

  const updateDryRunCredential = (key: string, value: string) => {
    clearDryRunOutput();
    setDryRunCredentials((previous) => ({ ...previous, [key]: value }));
  };

  const updateDryRunKind = (kind: ScriptKind) => {
    clearDryRunOutput();
    setDryRunKind(kind);
  };

  const handleDryRun = async () => {
    clearDryRunOutput();
    const runVersion = dryRunVersion;
    setDryRunRunning(true);
    try {
      let response;
      if (editingProvider?.id) {
        response = await dryRunProviderScript(editingProvider.id, {
          kind: dryRunKind(),
          credentials: dryRunCredentials(),
          script: formScript(),
          config: collectConfig(),
        });
      } else {
        const timeoutSeconds = parseOptionalPositiveInt(formScriptTimeout());
        if (timeoutSeconds === null) {
          setDryRunError("脚本超时必须为正整数（秒）");
          return;
        }
        const memoryMiB = parseOptionalPositiveInt(formScriptMemory());
        if (memoryMiB === null) {
          setDryRunError("脚本内存上限必须为正整数（MiB）");
          return;
        }
        response = await dryRunUnsavedProviderScript({
          kind: dryRunKind(),
          credentials: dryRunCredentials(),
          script: formScript(),
          config: collectConfig(),
          scriptTimeoutSeconds: timeoutSeconds ?? 0,
          scriptMemoryMiB: memoryMiB ?? 0,
          provider: {
            id: formID().trim(),
            name: formName().trim(),
            website: formWebsite().trim(),
          },
        });
      }
      if (runVersion !== dryRunVersion) return;
      setDryRunLogs(response.logs ?? []);
      if (response.error) {
        setDryRunError(response.error);
      } else if (response.result) {
        setDryRunResult(JSON.stringify(response.result, null, 2));
      }
    } catch (runError) {
      if (runVersion !== dryRunVersion) return;
      setDryRunError(
        runError instanceof Error ? runError.message : "试运行失败"
      );
    } finally {
      if (runVersion === dryRunVersion) {
        setDryRunRunning(false);
      }
    }
  };

  const adapterFor = (capability: "usage" | "balance"): string | undefined => {
    const declared = editingProvider?.capabilities?.[capability]?.adapter;
    return declared || "script";
  };

  const handleSubmit = async (event: Event) => {
    event.preventDefault();
    clearDryRunOutput();
    const id = mode === "edit" ? (editingProvider?.id ?? "") : formID().trim();
    const name = formName().trim();
    if (mode === "create" && !id) {
      setError("请输入提供商 ID");
      return;
    }
    if (!name) {
      setError("请输入提供商名称");
      return;
    }
    const subscriptionTypes = ALL_SUBSCRIPTION_TYPES.filter((type) =>
      formSubscriptionTypes().includes(type)
    );
    if (subscriptionTypes.length === 0) {
      setError("请至少选择一种订阅类型");
      return;
    }
    const values: ProviderFormValues = {
      id,
      name,
      description: formDescription().trim(),
      website: formWebsite().trim(),
      subscriptionTypes,
    };
    if (!isBuiltin()) {
      const timeoutSeconds = parseOptionalPositiveInt(formScriptTimeout());
      if (timeoutSeconds === null) {
        setError("脚本超时必须为正整数（秒）");
        return;
      }
      const memoryMiB = parseOptionalPositiveInt(formScriptMemory());
      if (memoryMiB === null) {
        setError("脚本内存上限必须为正整数（MiB）");
        return;
      }
      values.credentialFields = formCredentialFields().map((field) => ({
        key: field.key.trim(),
        label: field.label.trim(),
        type: field.type,
        required: field.required === true,
      }));
      values.modelsApiUrl = formModelsApiUrl().trim();
      values.capabilities = {
        usage: {
          supported: formUsageSupported(),
          adapter: formUsageSupported() ? adapterFor("usage") : "",
        },
        balance: {
          supported: formBalanceSupported(),
          adapter: formBalanceSupported() ? adapterFor("balance") : "",
        },
        models: { supported: false },
      };
      values.script = formScript();
      values.config = collectConfig();
      values.scriptTimeoutSeconds = timeoutSeconds ?? 0;
      values.scriptMemoryMiB = memoryMiB ?? 0;
    }
    setSubmitting(true);
    setError(null);
    try {
      await props.onSubmit(values);
    } catch (submitError) {
      if (submitError instanceof ProviderSubscriptionConflictError) {
        setError(
          `订阅类型声明与以下订阅冲突：${submitError.subscriptions
            .map((item) => item.name)
            .join("、")}`
        );
      } else {
        setError(
          submitError instanceof Error ? submitError.message : "保存提供商失败"
        );
      }
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <div class="dialog-backdrop" role="presentation">
      <div
        class="dialog"
        role="dialog"
        aria-modal="true"
        aria-label={mode === "create" ? "新建提供商" : "编辑提供商"}
        tabindex="-1"
        ref={dialogFocus.ref}
        onKeyDown={dialogFocus.onKeyDown}
      >
        <h2>{mode === "create" ? "新建提供商" : "编辑提供商"}</h2>
        <Show when={mode === "edit" && editingProvider}>
          <p class="provider-id">ID：{editingProvider?.id}</p>
        </Show>
        <form onSubmit={(event) => void handleSubmit(event)} autocomplete="off">
          <div class="form-grid">
            <Show when={mode === "create"}>
              <label for="provider-id">
                <span>ID *</span>
                <input
                  id="provider-id"
                  value={formID()}
                  onInput={(event) => setFormID(event.currentTarget.value)}
                  placeholder="小写字母、数字、- 或 _"
                  required
                  autocomplete="off"
                />
              </label>
            </Show>
            <label for="provider-name">
              <span>名称 *</span>
              <input
                id="provider-name"
                value={formName()}
                onInput={(event) => setFormName(event.currentTarget.value)}
                placeholder="输入提供商名称"
                required
                autocomplete="off"
              />
            </label>
            <label for="provider-description">
              <span>描述</span>
              <input
                id="provider-description"
                value={formDescription()}
                onInput={(event) =>
                  setFormDescription(event.currentTarget.value)
                }
                placeholder="输入提供商描述"
                autocomplete="off"
              />
            </label>
            <label for="provider-website">
              <span>网站</span>
              <input
                id="provider-website"
                value={formWebsite()}
                onInput={(event) => setFormWebsite(event.currentTarget.value)}
                placeholder="https://example.com"
                autocomplete="off"
              />
            </label>

            <div class="form-field-wide">
              <span class="form-label">订阅类型 *</span>
              <div class="checkbox-row">
                <For each={ALL_SUBSCRIPTION_TYPES}>
                  {(type) => (
                    <label class="checkbox-chip">
                      <input
                        type="checkbox"
                        checked={formSubscriptionTypes().includes(type)}
                        onChange={(event) =>
                          toggleSubscriptionType(
                            type,
                            event.currentTarget.checked
                          )
                        }
                      />
                      {SUBSCRIPTION_TYPE_LABELS[type]}
                    </label>
                  )}
                </For>
              </div>
            </div>

            <Show when={isBuiltin()}>
              <p class="provider-readonly-note form-field-wide">
                凭据字段、订阅方案和查询能力由内置实现定义，只读展示。
              </p>
            </Show>

            <Show when={!isBuiltin()}>
              <div class="form-field-wide">
                <span class="form-label">查询能力</span>
                <div class="checkbox-row">
                  <label class="checkbox-chip">
                    <input
                      type="checkbox"
                      checked={formUsageSupported()}
                      onChange={(event) =>
                        setFormUsageSupported(event.currentTarget.checked)
                      }
                    />
                    支持用量查询
                  </label>
                  <label class="checkbox-chip">
                    <input
                      type="checkbox"
                      checked={formBalanceSupported()}
                      onChange={(event) =>
                        setFormBalanceSupported(event.currentTarget.checked)
                      }
                    />
                    支持余额查询
                  </label>
                </div>
                <p class="form-hint">
                  用量和余额查询使用该提供商的脚本适配器；填写模型列表地址后自动支持模型查询。
                </p>
              </div>

              <label for="provider-models-url" class="form-field-wide">
                <span>模型查询 API（OpenAI 兼容）</span>
                <input
                  id="provider-models-url"
                  value={formModelsApiUrl()}
                  onInput={(event) =>
                    setFormModelsApiUrl(event.currentTarget.value)
                  }
                  placeholder="https://example.com/v1/models"
                  autocomplete="off"
                />
              </label>

              <div class="form-field-wide provider-script-editor">
                <div class="form-label-row">
                  <label for="provider-script">
                    <span>脚本</span>
                  </label>
                  <button
                    type="button"
                    class="ghost"
                    onClick={() => updateScript(SCRIPT_TEMPLATE)}
                  >
                    插入脚本模板
                  </button>
                </div>
                <textarea
                  id="provider-script"
                  rows="12"
                  spellcheck={false}
                  value={formScript()}
                  onInput={(event) => updateScript(event.currentTarget.value)}
                  placeholder="(http, kind, subscription, provider) => result"
                />
                <p class="form-hint">
                  求值结果必须是一个函数：(http, kind, subscription, provider)
                  =&gt; result；只能使用 JS 内建对象和注入的 http.request，最大
                  64 KiB。
                </p>
              </div>

              <div class="form-field-wide provider-config-editor">
                <div class="form-label-row">
                  <span class="form-label">提供商配置</span>
                  <button type="button" class="ghost" onClick={addConfigEntry}>
                    添加配置项
                  </button>
                </div>
                <p class="form-hint">
                  以字符串键值对传给脚本的 provider.config，例如站点地址
                  baseUrl。
                </p>
                <For each={formConfig()}>
                  {(entry, index) => (
                    <div class="provider-config-row">
                      <input
                        aria-label="配置键"
                        placeholder="配置键"
                        value={entry.key}
                        onInput={(event) =>
                          updateConfigEntry(index(), {
                            key: event.currentTarget.value,
                          })
                        }
                      />
                      <input
                        aria-label="配置值"
                        placeholder="配置值"
                        value={entry.value}
                        onInput={(event) =>
                          updateConfigEntry(index(), {
                            value: event.currentTarget.value,
                          })
                        }
                      />
                      <button
                        type="button"
                        class="ghost"
                        onClick={() => removeConfigEntry(index())}
                      >
                        删除
                      </button>
                    </div>
                  )}
                </For>
              </div>

              <label for="provider-script-timeout">
                <span>脚本超时（秒）</span>
                <input
                  id="provider-script-timeout"
                  type="number"
                  min="1"
                  max="300"
                  placeholder="默认 30"
                  value={formScriptTimeout()}
                  onInput={(event) =>
                    setFormScriptTimeout(event.currentTarget.value)
                  }
                />
              </label>
              <label for="provider-script-memory">
                <span>脚本内存上限（MiB）</span>
                <input
                  id="provider-script-memory"
                  type="number"
                  min="16"
                  max="512"
                  placeholder="默认 64"
                  value={formScriptMemory()}
                  onInput={(event) =>
                    setFormScriptMemory(event.currentTarget.value)
                  }
                />
              </label>

              <div class="form-field-wide provider-credential-editor">
                <div class="form-label-row">
                  <span class="form-label">凭据字段</span>
                  <button
                    type="button"
                    class="ghost"
                    onClick={addCredentialField}
                  >
                    添加凭据字段
                  </button>
                </div>
                <For each={formCredentialFields()}>
                  {(field, index) => (
                    <div class="provider-credential-row">
                      <input
                        aria-label="字段键"
                        placeholder="字段键"
                        value={field.key}
                        onInput={(event) =>
                          updateCredentialField(index(), {
                            key: event.currentTarget.value,
                          })
                        }
                      />
                      <input
                        aria-label="字段标签"
                        placeholder="字段标签"
                        value={field.label}
                        onInput={(event) =>
                          updateCredentialField(index(), {
                            label: event.currentTarget.value,
                          })
                        }
                      />
                      <select
                        aria-label="字段类型"
                        value={field.type}
                        onChange={(event) =>
                          updateCredentialField(index(), {
                            type: event.currentTarget.value as
                              "text" | "password",
                          })
                        }
                      >
                        <option value="text">文本</option>
                        <option value="password">密码</option>
                      </select>
                      <label class="checkbox-chip">
                        <input
                          type="checkbox"
                          checked={field.required === true}
                          onChange={(event) =>
                            updateCredentialField(index(), {
                              required: event.currentTarget.checked,
                            })
                          }
                        />
                        必填
                      </label>
                      <button
                        type="button"
                        class="ghost"
                        onClick={() => removeCredentialField(index())}
                      >
                        删除
                      </button>
                    </div>
                  )}
                </For>
              </div>

              <div class="form-field-wide script-dry-run">
                <h3>试运行</h3>
                <p class="form-hint">
                  临时填写凭据试运行当前编辑器里的脚本与提供商配置；凭据不会保存。
                </p>
                <div class="script-dry-run-controls">
                  <label for="script-dry-run-kind">
                    <span>查询类型</span>
                    <select
                      id="script-dry-run-kind"
                      aria-label="查询类型"
                      value={dryRunKind()}
                      onChange={(event) =>
                        updateDryRunKind(
                          event.currentTarget.value as ScriptKind
                        )
                      }
                    >
                      <option value="usage">用量查询</option>
                      <option value="balance">余额查询</option>
                    </select>
                  </label>
                  <For
                    each={formCredentialFields().filter(
                      (field) => field.key.trim() !== ""
                    )}
                  >
                    {(field) => (
                      <label for={`dry-run-credential-${field.key}`}>
                        <span>试运行凭据 {field.label || field.key}</span>
                        <input
                          id={`dry-run-credential-${field.key}`}
                          type={field.type === "password" ? "password" : "text"}
                          value={dryRunCredentials()[field.key] ?? ""}
                          onInput={(event) =>
                            updateDryRunCredential(
                              field.key,
                              event.currentTarget.value
                            )
                          }
                          autocomplete="off"
                        />
                      </label>
                    )}
                  </For>
                </div>
                <div class="script-dry-run-actions">
                  <button
                    type="button"
                    class="ghost"
                    disabled={dryRunRunning()}
                    onClick={() => void handleDryRun()}
                  >
                    {dryRunRunning() ? "试运行中..." : "试运行"}
                  </button>
                </div>
                <Show when={dryRunError()}>
                  <p class="form-error" role="alert">
                    {dryRunError()}
                  </p>
                </Show>
                <Show when={dryRunResult()}>
                  <div class="script-dry-run-result">
                    <h4>返回结果</h4>
                    <pre role="status">{dryRunResult()}</pre>
                  </div>
                </Show>
                <div class="script-dry-run-logs">
                  <h4>脚本日志</h4>
                  <Show
                    when={dryRunLogs().length > 0}
                    fallback={<p class="form-hint">无脚本输出</p>}
                  >
                    <pre>{dryRunLogs().join("\n")}</pre>
                  </Show>
                </div>
              </div>
            </Show>
          </div>
          <Show when={error()}>
            <p class="form-error" role="alert">
              {error()}
            </p>
          </Show>
          <div class="form-actions">
            <button type="button" class="ghost" onClick={() => props.onClose()}>
              取消
            </button>
            <button type="submit" disabled={submitting()}>
              {mode === "create" ? "创建" : "保存"}
            </button>
          </div>
        </form>
      </div>
    </div>
  );
};

type DialogState =
  | { mode: "create"; initialName: string }
  | { mode: "edit"; provider: EnrichedProvider };

interface DeleteConflict {
  providerName: string;
  subscriptions: ProviderReference[];
  tools: ProviderReference[];
}

export const ProvidersPage: Component = () => {
  const [providers, setProviders] = createSignal<EnrichedProvider[] | null>(
    null
  );
  const [unregistered, setUnregistered] = createSignal<
    UnregisteredProviderName[]
  >([]);
  const [loading, setLoading] = createSignal(true);
  const [error, setError] = createSignal<string | null>(null);
  const [deleteConflict, setDeleteConflict] =
    createSignal<DeleteConflict | null>(null);
  const [dialog, setDialog] = createSignal<DialogState | null>(null);
  const [busyID, setBusyID] = createSignal<string | null>(null);

  const message = (value: unknown, fallback: string) =>
    value instanceof Error ? value.message : fallback;

  const replaceProvider = (
    id: string,
    updater: (provider: EnrichedProvider) => EnrichedProvider
  ) => {
    setProviders((previous) =>
      previous
        ? previous.map((provider) =>
            provider.id === id ? updater(provider) : provider
          )
        : previous
    );
  };

  onMount(async () => {
    try {
      const [registry, names] = await Promise.all([
        fetchProviderRegistry(true),
        fetchUnregisteredProviders(),
      ]);
      setProviders(registry);
      setUnregistered(names);
    } catch (loadError) {
      setError(
        loadError instanceof Error ? loadError.message : String(loadError)
      );
    } finally {
      setLoading(false);
    }
  });

  const openCreate = (initialName: string) => {
    setDialog({ mode: "create", initialName });
  };

  const openEdit = (provider: EnrichedProvider) => {
    setDialog({ mode: "edit", provider });
  };

  const normalizedEnriched = (
    provider: Partial<EnrichedProvider>
  ): EnrichedProvider => ({
    id: provider.id ?? "",
    name: provider.name ?? "",
    ...provider,
    supportsBalanceQuery: provider.supportsBalanceQuery ?? false,
    supportsUsageQuery: provider.supportsUsageQuery ?? false,
    supportsModelsQuery: provider.supportsModelsQuery ?? false,
    subscriptionCount: provider.subscriptionCount ?? 0,
    toolCount: provider.toolCount ?? 0,
  });

  const handleSubmit = async (values: ProviderFormValues) => {
    const current = dialog();
    if (!current) return;
    if (current.mode === "create") {
      const created = await createProvider({
        id: values.id,
        name: values.name,
        description: values.description,
        website: values.website,
        subscriptionTypes: values.subscriptionTypes,
        credentialFields: values.credentialFields ?? [],
        capabilities: values.capabilities,
        modelsApiUrl: values.modelsApiUrl ?? "",
        script: values.script ?? "",
        config: values.config ?? {},
        scriptTimeoutSeconds: values.scriptTimeoutSeconds ?? 0,
        scriptMemoryMiB: values.scriptMemoryMiB ?? 0,
      });
      setProviders((previous) => [
        ...(previous ?? []),
        normalizedEnriched(created),
      ]);
    } else {
      const updates: Record<string, unknown> = {
        name: values.name,
        description: values.description,
        website: values.website,
        subscriptionTypes: values.subscriptionTypes,
      };
      if (current.provider.isBuiltin !== true) {
        updates.credentialFields = values.credentialFields ?? [];
        updates.capabilities = values.capabilities;
        updates.modelsApiUrl = values.modelsApiUrl ?? "";
        updates.script = values.script ?? "";
        updates.config = values.config ?? {};
        updates.scriptTimeoutSeconds = values.scriptTimeoutSeconds ?? 0;
        updates.scriptMemoryMiB = values.scriptMemoryMiB ?? 0;
      }
      const updated = await updateProvider(current.provider.id, updates);
      replaceProvider(current.provider.id, (provider) => ({
        ...provider,
        ...normalizedEnriched({ ...provider, ...updated }),
      }));
    }
    setDialog(null);
  };

  const handleToggle = async (provider: EnrichedProvider) => {
    setError(null);
    setDeleteConflict(null);
    setBusyID(provider.id);
    try {
      const updated = await updateProvider(provider.id, {
        enabled: provider.enabled === false,
      });
      replaceProvider(provider.id, (current) => ({ ...current, ...updated }));
    } catch (toggleError) {
      setError(message(toggleError, "切换提供商状态失败"));
    } finally {
      setBusyID(null);
    }
  };

  const handleDelete = async (provider: EnrichedProvider) => {
    if (
      typeof window !== "undefined" &&
      !window.confirm(`确定要删除提供商「${provider.name}」吗？`)
    ) {
      return;
    }
    setError(null);
    setDeleteConflict(null);
    setBusyID(provider.id);
    try {
      await deleteProvider(provider.id);
      if (provider.isBuiltin) {
        // Built-ins keep a tombstone so startup seeding never resurrects
        // them; the card stays visible as deleted with the restore action.
        replaceProvider(provider.id, (current) => ({
          ...current,
          deleted: true,
        }));
      } else {
        setProviders((previous) =>
          previous
            ? previous.filter((item) => item.id !== provider.id)
            : previous
        );
      }
    } catch (deleteError) {
      if (deleteError instanceof ProviderInUseError) {
        setDeleteConflict({
          providerName: provider.name,
          subscriptions: deleteError.subscriptions,
          tools: deleteError.tools,
        });
      } else {
        setError(message(deleteError, "删除提供商失败"));
      }
    } finally {
      setBusyID(null);
    }
  };

  const handleRestore = async (provider: EnrichedProvider) => {
    setError(null);
    setDeleteConflict(null);
    setBusyID(provider.id);
    try {
      const restored = await restoreProvider(provider.id);
      replaceProvider(provider.id, (current) => ({
        ...current,
        ...restored,
        deleted: false,
      }));
    } catch (restoreError) {
      setError(message(restoreError, "恢复默认失败"));
    } finally {
      setBusyID(null);
    }
  };

  return (
    <MainPageShell activePage="providers">
      <main class="providers-page">
        <header class="providers-header">
          <div>
            <h2>提供商管理</h2>
            <p class="tagline">管理内置提供商和自定义提供商</p>
          </div>
          <button type="button" onClick={() => openCreate("")}>
            新建提供商
          </button>
        </header>

        <Show when={error()}>
          <div class="error-banner" role="alert">
            <span>{error()}</span>
            <button
              type="button"
              class="ghost"
              aria-label="关闭错误提示"
              onClick={() => setError(null)}
            >
              <CloseIcon />
            </button>
          </div>
        </Show>

        <Show when={deleteConflict()}>
          {(conflict) => (
            <div class="error-banner" role="alert">
              <div>
                <p>
                  无法删除提供商「{conflict().providerName}
                  」，以下记录正在引用它：
                </p>
                <Show when={conflict().subscriptions.length > 0}>
                  <p>
                    订阅：
                    {conflict()
                      .subscriptions.map((item) => item.name)
                      .join("、")}
                  </p>
                </Show>
                <Show when={conflict().tools.length > 0}>
                  <p>
                    工具：
                    {conflict()
                      .tools.map((item) => item.name)
                      .join("、")}
                  </p>
                </Show>
              </div>
              <button
                type="button"
                class="ghost"
                aria-label="关闭删除提示"
                onClick={() => setDeleteConflict(null)}
              >
                <CloseIcon />
              </button>
            </div>
          )}
        </Show>

        <Show when={!loading()} fallback={<p class="loading">加载中...</p>}>
          <Show
            when={providers()}
            fallback={
              <p class="form-error" role="alert">
                加载失败：{error()}
              </p>
            }
          >
            {(registry) => (
              <section class="provider-grid" aria-label="提供商列表">
                <For each={registry()}>
                  {(provider) => (
                    <ProviderCard
                      provider={provider}
                      onEdit={openEdit}
                      onToggle={(item) => void handleToggle(item)}
                      onDelete={(item) => void handleDelete(item)}
                      onRestore={(item) => void handleRestore(item)}
                    />
                  )}
                </For>
              </section>
            )}
          </Show>

          <section class="unregistered-section">
            <h2>未注册的提供商名称</h2>
            <p>订阅或工具选择「其他」时填写的自定义名称，按使用次数统计。</p>
            <Show
              when={unregistered().length > 0}
              fallback={
                <div class="unregistered-card">
                  <p class="unregistered-empty">暂无未注册的提供商名称。</p>
                </div>
              }
            >
              <div class="unregistered-card">
                <For each={unregistered()}>
                  {(item) => (
                    <div class="unregistered-row">
                      <span class="unregistered-name">{item.name}</span>
                      <span class="unregistered-actions">
                        <span class="unregistered-count">
                          {item.count} 次使用
                        </span>
                        <button
                          type="button"
                          class="ghost"
                          disabled={busyID() !== null}
                          onClick={() => openCreate(item.name)}
                        >
                          创建为提供商
                        </button>
                      </span>
                    </div>
                  )}
                </For>
              </div>
            </Show>
          </section>
        </Show>

        <Show when={dialog()}>
          {(state) => (
            <ProviderFormDialog
              mode={state().mode}
              provider={
                state().mode === "edit"
                  ? (state() as { mode: "edit"; provider: EnrichedProvider })
                      .provider
                  : undefined
              }
              initialName={
                state().mode === "create"
                  ? (state() as { mode: "create"; initialName: string })
                      .initialName
                  : undefined
              }
              onClose={() => setDialog(null)}
              onSubmit={handleSubmit}
            />
          )}
        </Show>
      </main>
    </MainPageShell>
  );
};
