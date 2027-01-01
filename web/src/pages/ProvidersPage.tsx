// ProvidersPage: provider management (#52) on top of the read-only registry
// browser (#43). Identity, capability badges, plans and the unregistered-name
// section come from /api/providers?includeDeleted=1 and
// /api/providers/unregistered; management mutations go to the #52 endpoints.

import { createSignal, For, onMount, Show, type Component } from "solid-js";
import { CloseIcon, DragIcon } from "../components/icons.tsx";
import { MainPageShell } from "../components/MainPageShell";
import { createDialogFocus } from "../lib/dialogFocus";
import {
  createProvider,
  deleteProvider,
  fetchProviderRegistry,
  fetchUnregisteredProviders,
  ProviderInUseError,
  restoreProvider,
  updateProvider,
} from "../subscriptions/api";
import type {
  CredentialField,
  EnrichedProvider,
  PlanDefinition,
  ProviderReference,
  UnregisteredProviderName,
} from "../subscriptions/types";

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
              {field.type === "password" ? "密码" : "文本"}）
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
}

interface ProviderFormDialogProps {
  mode: "create" | "edit";
  provider?: EnrichedProvider;
  initialName?: string;
  onClose: () => void;
  onSubmit: (values: ProviderFormValues) => Promise<void>;
}

const ProviderFormDialog: Component<ProviderFormDialogProps> = (props) => {
  const [formID, setFormID] = createSignal("");
  const [formName, setFormName] = createSignal(
    props.mode === "edit"
      ? (props.provider?.name ?? "")
      : (props.initialName ?? "")
  );
  const [formDescription, setFormDescription] = createSignal(
    props.provider?.description ?? ""
  );
  const [formWebsite, setFormWebsite] = createSignal(
    props.provider?.website ?? ""
  );
  const [error, setError] = createSignal<string | null>(null);
  const [submitting, setSubmitting] = createSignal(false);

  const dialogFocus = createDialogFocus(() => props.onClose());

  const handleSubmit = async (event: Event) => {
    event.preventDefault();
    const id =
      props.mode === "edit" ? (props.provider?.id ?? "") : formID().trim();
    const name = formName().trim();
    if (props.mode === "create" && !id) {
      setError("请输入提供商 ID");
      return;
    }
    if (!name) {
      setError("请输入提供商名称");
      return;
    }
    setSubmitting(true);
    setError(null);
    try {
      await props.onSubmit({
        id,
        name,
        description: formDescription().trim(),
        website: formWebsite().trim(),
      });
    } catch (submitError) {
      setError(
        submitError instanceof Error ? submitError.message : "保存提供商失败"
      );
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
        aria-label={props.mode === "create" ? "新建提供商" : "编辑提供商"}
        tabindex="-1"
        ref={dialogFocus.ref}
        onKeyDown={dialogFocus.onKeyDown}
      >
        <h2>{props.mode === "create" ? "新建提供商" : "编辑提供商"}</h2>
        <Show when={props.mode === "edit" && props.provider}>
          <p class="provider-id">ID：{props.provider?.id}</p>
        </Show>
        <form onSubmit={(event) => void handleSubmit(event)} autocomplete="off">
          <div class="form-grid">
            <Show when={props.mode === "create"}>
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
              {props.mode === "create" ? "创建" : "保存"}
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

  const handleSubmit = async (values: ProviderFormValues) => {
    const current = dialog();
    if (!current) return;
    if (current.mode === "create") {
      const created = await createProvider({
        id: values.id,
        name: values.name,
        description: values.description,
        website: values.website,
      });
      setProviders((previous) => [
        ...(previous ?? []),
        {
          ...created,
          supportsBalanceQuery: false,
          supportsUsageQuery: false,
          supportsModelsQuery: false,
          subscriptionCount: 0,
          toolCount: 0,
        },
      ]);
    } else {
      const updated = await updateProvider(current.provider.id, {
        name: values.name,
        description: values.description,
        website: values.website,
      });
      replaceProvider(current.provider.id, (provider) => ({
        ...provider,
        ...updated,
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
                  <p class="unregistered-empty">
                    暂无使用中的自定义提供商名称。
                  </p>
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
