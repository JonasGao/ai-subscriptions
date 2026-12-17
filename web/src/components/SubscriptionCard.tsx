import {
  batch,
  createEffect,
  createSignal,
  createUniqueId,
  For,
  onCleanup,
  Show,
  type Component,
} from "solid-js";
import type {
  Provider,
  Subscription,
  SubscriptionStatus,
  Tag,
  TopUpChange,
} from "../subscriptions/types";
import { resolveStatus } from "../subscriptions/status";
import { createSubscriptionQuery } from "../subscriptions/query";
import {
  resolveModelsApiUrl,
  resolveModelsRequireCredentials,
  resolveQueryKind,
} from "../subscriptions/urls";
import { getAmountPercent } from "../subscriptions/usage";
import {
  BalanceInfoRows,
  hasBalanceDetails,
  oneTimeBalance,
  oneTimeProgress,
  QuotaProgress,
  UsageWarnings,
  UsageWindows,
} from "./query-display";
import { ModelListDialog } from "./ModelListDialog";
import { BalanceEditDialog } from "./BalanceEditDialog";
import { TimetableAxis } from "./TimetableAxis";
import { useSortableRow } from "../lib/dnd";
import { createDialogFocus } from "../lib/dialogFocus";
import { DragIcon, PencilIcon } from "./icons";

interface SubscriptionCardProps {
  subscription: Subscription;
  /** 1-based position in the visible list; drives the 序号 column. */
  index?: number;
  tags?: Tag[];
  providers?: Provider[];
  detailsExpanded?: boolean;
  onToggleDetails?: () => void;
  onDetailsAvailable?: (id: string, available: boolean) => void;
  onEdit: (subscription: Subscription) => void;
  onDelete: (id: string) => void;
  onStatusChange: (id: string, status: "active" | "paused") => void;
  onBalanceUpdate?: (id: string, balance: number, currency: string) => void;
  onManualBalanceSave?: (id: string, balance: number) => Promise<void>;
  onSubscriptionUpdate?: (subscription: Subscription) => void;
  onTopUpChange?: (change: TopUpChange) => Promise<Subscription>;
  /** Manual schedule exhaustion switch (ADR-0007); omitted makes status read-only. */
  onScheduleToggle?: (
    subscriptionId: string,
    scheduleId: string,
    exhausted: boolean
  ) => void;
}

const STATUS_LABELS: Record<SubscriptionStatus, string> = {
  active: "活跃",
  paused: "暂停",
  cancelled: "已取消",
};

export function getStatusLabel(status: SubscriptionStatus): string {
  return STATUS_LABELS[status] ?? status;
}

export function getPlanName(
  provider: string | undefined,
  planId: string | undefined,
  providers: Provider[]
): string | null {
  if (!planId) return null;
  const found = providers.find((item) => item.id === provider);
  return found?.plans?.find((plan) => plan.id === planId)?.name ?? null;
}

export function getProviderName(
  provider: string,
  providerCustom: string | undefined,
  providers: Provider[]
): string {
  if (provider === "other" && providerCustom) return providerCustom;
  const found = providers.find((item) => item.id === provider);
  return found?.name || provider;
}

export function getTypeLabel(type: string): string {
  return type === "recurring" ? "周期性" : "一次性";
}

function priceLabel(subscription: Subscription): string {
  const amount = `¥${subscription.price.toFixed(2)}`;
  if (subscription.subscriptionType === "one-time") return amount;
  return subscription.billingCycle === "yearly"
    ? `${amount}/年`
    : `${amount}/月`;
}

function formatTopUpTime(value: string): string {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return value;
  return new Intl.DateTimeFormat("zh-CN", {
    year: "numeric",
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
  }).format(date);
}

function toLocalDateTimeInput(value: string): string {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return "";

  const localDate = new Date(
    date.getTime() - date.getTimezoneOffset() * 60_000
  );
  return localDate.toISOString().slice(0, 16);
}

function fromLocalDateTimeInput(value: string): string {
  if (!value) return "";
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? "" : date.toISOString();
}

function cycleLabel(subscription: Subscription): string {
  if (subscription.subscriptionType === "one-time") return "一次性";
  return subscription.billingCycle === "yearly" ? "年付" : "月付";
}

/**
 * The row keeps quota progress visible while its timetable, recharge history
 * and other details can be opened on demand.
 */
export const SubscriptionCard: Component<SubscriptionCardProps> = (props) => {
  let actionsMenu: HTMLDivElement | undefined;
  let actionsPanel: HTMLDivElement | undefined;
  let actionsTrigger: HTMLButtonElement | undefined;
  const actionsMenuId = `subscription-actions-${createUniqueId()}`;
  const [actionsOpen, setActionsOpen] = createSignal(false);

  const runMenuAction = (action: () => void) => {
    actionsTrigger?.focus();
    setActionsOpen(false);
    action();
  };

  createEffect(() => {
    if (!actionsOpen()) return;
    if (actionsPanel && actionsTrigger) {
      const triggerBounds = actionsTrigger.getBoundingClientRect();
      const spaceBelow = window.innerHeight - triggerBounds.bottom;
      const needsSpace = actionsPanel.offsetHeight + 4 > spaceBelow;
      actionsPanel.classList.toggle(
        "opens-up",
        needsSpace && triggerBounds.top > spaceBelow
      );
    }
    const dismissOutside = (event: PointerEvent) => {
      if (
        event.target instanceof Node &&
        !actionsMenu?.contains(event.target)
      ) {
        setActionsOpen(false);
      }
    };
    document.addEventListener("pointerdown", dismissOutside);
    onCleanup(() =>
      document.removeEventListener("pointerdown", dismissOutside)
    );
  });

  const detailsId = `subscription-details-${createUniqueId()}`;
  const [localDetailsExpanded, setLocalDetailsExpanded] = createSignal(false);
  const detailsExpanded = () => props.detailsExpanded ?? localDetailsExpanded();
  const toggleDetails = () => {
    if (props.onToggleDetails) props.onToggleDetails();
    else setLocalDetailsExpanded((expanded) => !expanded);
  };
  const [deleteOpen, setDeleteOpen] = createSignal(false);
  const [deleteStep, setDeleteStep] = createSignal<1 | 2>(1);
  const [modelsOpen, setModelsOpen] = createSignal(false);
  const [balanceEditOpen, setBalanceEditOpen] = createSignal(false);
  const [topUpOpen, setTopUpOpen] = createSignal(false);
  const [editingTopUp, setEditingTopUp] = createSignal<string | undefined>();
  const [topUpAmount, setTopUpAmount] = createSignal("");
  const [topUpDate, setTopUpDate] = createSignal("");
  const [topUpError, setTopUpError] = createSignal<string | null>(null);
  const [saveStatus, setSaveStatus] = createSignal<string | null>(null);
  const sortable = useSortableRow(props.subscription.id);

  const subscriptionTags = () =>
    (props.subscription.tagIds ?? [])
      .map((tagId) => (props.tags ?? []).find((tag) => tag.id === tagId))
      .filter((tag): tag is Tag => Boolean(tag));

  const topUps = () =>
    [...(props.subscription.topUps ?? [])].sort((a, b) =>
      a.occurredAt.localeCompare(b.occurredAt)
    );

  const isRecurring = () => props.subscription.subscriptionType === "recurring";
  const canToggleStatus = () =>
    props.subscription.status === "active" ||
    props.subscription.status === "paused";
  const statusReason = () => resolveStatus(props.subscription);
  const planName = () =>
    getPlanName(
      props.subscription.provider,
      props.subscription.planId,
      props.providers ?? []
    );

  const providerConfig = () =>
    (props.providers ?? []).find(
      (item) => item.id === props.subscription.provider
    );

  const queryKind = () =>
    resolveQueryKind(
      providerConfig(),
      props.subscription.subscriptionType,
      props.subscription.planId
    );

  const canQueryModels = () => {
    const provider = providerConfig();
    if (!provider) return false;
    return Boolean(resolveModelsApiUrl(provider, props.subscription.planId));
  };

  const modelsRequireCredentials = () => {
    const provider = providerConfig();
    if (!provider) return true;
    return resolveModelsRequireCredentials(provider, props.subscription.planId);
  };

  const query = createSubscriptionQuery({
    subscription: props.subscription,
    canQuery: () => queryKind() !== null,
    onEdit: props.onEdit,
    onBalanceUpdate: props.onBalanceUpdate,
    onSubscriptionUpdate: props.onSubscriptionUpdate,
    onScheduleToggle: props.onScheduleToggle,
  });

  const handleModelsClick = () => {
    // Auth-required endpoints with no credentials open the edit dialog; public
    // endpoints (modelsRequireCredentials: false) open the list directly.
    if (modelsRequireCredentials() && !props.subscription.hasCredentials) {
      props.onEdit(props.subscription);
      return;
    }
    setModelsOpen(true);
  };

  const balanceLabel = () =>
    oneTimeBalance(
      props.subscription,
      query.balance(),
      query.previousBalance()
    );

  // 一次性订阅的额度进度：当前值取实时查询到的可用额度，没查过就用台账里
  // 填写的余额；总值从当前 FIFO 充值批次起算。当前值超过总值按 100% 计。
  const quotaProgress = () =>
    oneTimeProgress(props.subscription, query.balance(), balanceLabel().amount);
  const quotaCurrent = () => quotaProgress().current;
  const quotaTotal = () => quotaProgress().total;
  const hasQuotaProgress = () =>
    !isRecurring() && getAmountPercent(quotaCurrent(), quotaTotal()) !== null;

  const closeDelete = () => {
    setDeleteStep(1);
    setDeleteOpen(false);
  };

  const deleteFocus = createDialogFocus(closeDelete);
  const confirmFocus = createDialogFocus(() => query.setConfirmOpen(false));
  const topUpFocus = createDialogFocus(() => setTopUpOpen(false));

  const toggleStatus = () => {
    if (!canToggleStatus()) return;
    props.onStatusChange(
      props.subscription.id,
      props.subscription.status === "active" ? "paused" : "active"
    );
  };

  const openTopUp = (entry?: {
    id: string;
    amount: number;
    occurredAt: string;
  }) => {
    setEditingTopUp(entry?.id);
    setTopUpAmount(entry ? String(entry.amount) : "");
    setTopUpDate(
      toLocalDateTimeInput(entry?.occurredAt ?? new Date().toISOString())
    );
    setTopUpError(null);
    setSaveStatus(null);
    setTopUpOpen(true);
  };

  const saveTopUp = async (event: SubmitEvent) => {
    event.preventDefault();
    setSaveStatus(null);
    setTopUpError(null);
    const amount = Number(topUpAmount());
    const occurredAt = fromLocalDateTimeInput(topUpDate());
    if (!Number.isFinite(amount) || amount < 0 || !occurredAt) {
      setTopUpError("请输入有效的充值金额和时间");
      return;
    }
    try {
      const topUpId = editingTopUp();
      const change: TopUpChange = topUpId
        ? { operation: "update", topUpId, amount, occurredAt }
        : { operation: "create", amount, occurredAt };
      const updated = await props.onTopUpChange?.(change);
      if (updated) {
        if (change.operation === "create") {
          query.addTopUpToBalance(change.amount);
        }
        props.onSubscriptionUpdate?.(updated);
      }
      setTopUpOpen(false);
      setSaveStatus("充值记录已保存");
    } catch (error) {
      setTopUpError(
        error instanceof Error ? error.message : "保存充值记录失败"
      );
    }
  };

  const removeTopUp = async (id: string, button: HTMLButtonElement) => {
    setSaveStatus(null);
    setTopUpError(null);
    try {
      const updated = await props.onTopUpChange?.({
        operation: "delete",
        topUpId: id,
      });
      if (updated) props.onSubscriptionUpdate?.(updated);
      setSaveStatus("充值记录已删除");
      if (!button.isConnected && document.activeElement === document.body) {
        actionsTrigger?.focus();
      }
    } catch (error) {
      setTopUpError(
        error instanceof Error ? error.message : "删除充值记录失败"
      );
    }
  };

  const showsTimetable = () =>
    isRecurring() &&
    (Boolean(props.subscription.renewalDate) ||
      props.subscription.resetSchedules?.some((schedule) => schedule.enabled));
  const balanceDetails = () => {
    const balance = query.balance();
    return balance && hasBalanceDetails(balance) ? balance : null;
  };
  const usageWindows = () => {
    const usage = query.usage();
    return usage && (usage.fiveHour || usage.weekly || usage.monthly)
      ? usage
      : null;
  };
  const warnings = () => query.usage()?.warnings;

  const hasDetails = () =>
    showsTimetable() ||
    Boolean(balanceDetails()) ||
    Boolean(warnings()?.length) ||
    Boolean(props.subscription.notes) ||
    (!isRecurring() && topUps().length > 0);

  const subscriptionId = props.subscription.id;
  createEffect(() => props.onDetailsAvailable?.(subscriptionId, hasDetails()));
  onCleanup(() => props.onDetailsAvailable?.(subscriptionId, false));

  return (
    <article
      ref={sortable.ref}
      class="subscription-card"
      classList={{ "subscription-card-menu-open": actionsOpen() }}
      role="row"
      style={{ ...sortable.style(), opacity: sortable.isActive() ? 0.5 : 1 }}
    >
      <div class="cell cell-num" role="cell">
        <button
          type="button"
          class="priority-drag-handle"
          aria-label="拖拽排序"
          {...sortable.attrs}
          ref={sortable.attach}
        >
          <Show when={props.index !== undefined}>
            <span class="row-num">{props.index}</span>
          </Show>
          <DragIcon />
        </button>
      </div>

      <div class="cell cell-service" role="cell">
        <h3>{props.subscription.name}</h3>
        <p class="service-meta">
          <span>
            {getProviderName(
              props.subscription.provider,
              props.subscription.providerCustom,
              props.providers ?? []
            )}
          </span>
          <Show when={planName()}>
            <span aria-hidden="true">·</span>
            <span>{planName()}</span>
          </Show>
          <span aria-hidden="true">·</span>
          <span>{props.subscription.category}</span>
          <For each={subscriptionTags()}>
            {(tag) => <span class="tag-chip-label">{tag.name}</span>}
          </For>
        </p>
      </div>

      <div class="cell cell-amount" role="cell">
        <span class="cell-label">{isRecurring() ? "价格" : "累计充值"}</span>
        <span class="cell-amount-value">{priceLabel(props.subscription)}</span>
        <Show when={!isRecurring()}>
          <span class="cell-balance">
            <Show
              when={props.onManualBalanceSave}
              fallback={
                <>
                  余 <span class="balance-amount">{balanceLabel().text}</span>
                </>
              }
            >
              {balanceLabel().amount != null && "余 "}
              <button
                type="button"
                class="balance-edit-trigger"
                aria-label={
                  balanceLabel().amount == null
                    ? "设置余额"
                    : `修改余额（${balanceLabel().text}）`
                }
                aria-haspopup="dialog"
                disabled={query.loading()}
                onClick={(event) => {
                  event.currentTarget.focus();
                  setSaveStatus(null);
                  setBalanceEditOpen(true);
                }}
              >
                <span class="balance-amount">
                  {balanceLabel().amount == null
                    ? "设置余额"
                    : balanceLabel().text}
                </span>
                <PencilIcon />
              </button>
            </Show>
            <Show when={balanceLabel().previous}>
              {(previous) => (
                <span class="balance-previous">（{previous()}）</span>
              )}
            </Show>
          </span>
        </Show>
      </div>

      <div class="cell cell-cycle" role="cell">
        <span class="cell-cycle-main">{cycleLabel(props.subscription)}</span>
        <Show when={isRecurring()}>
          <span class="cell-cycle-type">
            {getTypeLabel(props.subscription.subscriptionType)}
          </span>
        </Show>
      </div>

      <div class="cell cell-status" role="cell">
        <Show
          when={
            statusReason().reason.kind === "schedule-exhausted" &&
            (statusReason().reason as { scheduleIds: string[] }).scheduleIds
              .length > 0
          }
        >
          <span class="quota-exhausted">额度用尽</span>
        </Show>
        <button
          type="button"
          class={`status-badge status-${props.subscription.status}`}
          classList={{ clickable: canToggleStatus() }}
          onClick={toggleStatus}
          aria-pressed={
            canToggleStatus()
              ? props.subscription.status === "paused"
              : undefined
          }
          title={canToggleStatus() ? "切换状态" : undefined}
        >
          {getStatusLabel(props.subscription.status)}
        </button>
      </div>

      <div class="cell cell-quota" role="cell">
        <Show
          when={hasQuotaProgress() || usageWindows()}
          fallback={
            <Show when={!query.loading() && !query.error()}>
              <p class="quota-feedback">暂无额度进度</p>
            </Show>
          }
        >
          <div class="quota-progress-grid">
            <Show when={hasQuotaProgress()}>
              <QuotaProgress current={quotaCurrent()} total={quotaTotal()} />
            </Show>
            <Show when={usageWindows()}>
              {(usage) => <UsageWindows usage={usage()} />}
            </Show>
          </div>
        </Show>
        <Show when={query.loading()}>
          <p class="quota-feedback" role="status">
            正在查询额度…
          </p>
        </Show>
        <Show when={query.error()}>
          <p class="subscription-card-query-error" role="alert">
            {query.error()}
          </p>
        </Show>
        <Show when={saveStatus()}>
          <p class="quota-feedback" role="status">
            {saveStatus()}
          </p>
        </Show>
        <Show when={topUpError() && !topUpOpen()}>
          <p class="subscription-card-query-error" role="alert">
            {topUpError()}
          </p>
        </Show>
      </div>

      <div class="cell cell-actions" role="cell">
        <div class="subscription-action-line">
          <Show when={queryKind() !== null}>
            <button
              type="button"
              class="quota-query"
              onClick={query.handleQueryClick}
              disabled={query.loading()}
              title={
                query.inCooldown() && !query.loading()
                  ? "60 秒内已查询过，再次点击需确认"
                  : "查询额度"
              }
            >
              额度
            </button>
          </Show>
          <Show when={canQueryModels()}>
            <button
              type="button"
              class="model-query"
              onClick={handleModelsClick}
              title="模型列表"
            >
              模型
            </button>
          </Show>
        </div>
        <div class="subscription-action-line">
          <Show when={hasDetails()}>
            <button
              type="button"
              class="ghost subscription-toggle-details"
              aria-expanded={detailsExpanded()}
              aria-controls={detailsId}
              onClick={toggleDetails}
            >
              {detailsExpanded() ? "收起详情" : "展开详情"}
            </button>
          </Show>
          <div
            class="subscription-actions-menu"
            ref={actionsMenu}
            on:focusout={(event) => {
              // Mobile browsers (notably iOS Safari) can blur the trigger with
              // relatedTarget=null right before the tapped menu item's click.
              // Only close when focus lands on a concrete element outside the
              // menu; outside taps are already handled by pointerdown.
              const next = event.relatedTarget;
              if (next instanceof Node && !event.currentTarget.contains(next)) {
                setActionsOpen(false);
              }
            }}
            onKeyDown={(event) => {
              if (event.key === "Escape" && actionsOpen()) {
                event.preventDefault();
                actionsTrigger?.focus();
                setActionsOpen(false);
              }
            }}
          >
            <button
              ref={actionsTrigger}
              type="button"
              aria-expanded={actionsOpen()}
              aria-controls={actionsMenuId}
              onClick={() => {
                actionsTrigger?.focus();
                setActionsOpen((open) => !open);
              }}
            >
              更多
            </button>
            <div
              ref={actionsPanel}
              class="subscription-actions-panel"
              id={actionsMenuId}
              hidden={!actionsOpen()}
            >
              <button
                type="button"
                onClick={() =>
                  runMenuAction(() => props.onEdit(props.subscription))
                }
              >
                编辑
              </button>
              <Show when={!isRecurring() && props.onTopUpChange}>
                <button
                  type="button"
                  onClick={() => runMenuAction(() => openTopUp())}
                >
                  追加充值
                </button>
              </Show>
              <button
                type="button"
                class="danger"
                onClick={() => runMenuAction(() => setDeleteOpen(true))}
              >
                删除
              </button>
            </div>
          </div>
        </div>
      </div>

      <Show when={hasDetails()}>
        <div
          class="subscription-card-details"
          role="cell"
          aria-colspan="5"
          id={detailsId}
          hidden={!detailsExpanded()}
        >
          <Show when={detailsExpanded() && showsTimetable()}>
            <section
              class="subscription-reset-details"
              aria-label="续费与额度重置"
            >
              <h4>续费与额度重置</h4>
              <TimetableAxis
                renewalDate={props.subscription.renewalDate}
                resetSchedules={props.subscription.resetSchedules}
                usage={query.usage()}
                usageRequestedAt={query.usageRequestedAt()}
                onToggle={
                  props.onScheduleToggle &&
                  ((scheduleId, exhausted) =>
                    props.onScheduleToggle?.(
                      subscriptionId,
                      scheduleId,
                      exhausted
                    ))
                }
              />
            </section>
          </Show>
          <Show when={!isRecurring() && topUps().length > 0}>
            <section class="top-up-history" aria-label="充值记录">
              <h4>充值记录</h4>
              <ul>
                <For each={topUps()}>
                  {(entry) => (
                    <li>
                      <span>¥{entry.amount.toFixed(2)}</span>
                      <time dateTime={entry.occurredAt}>
                        {formatTopUpTime(entry.occurredAt)}
                      </time>
                      <div class="top-up-actions">
                        <button type="button" onClick={() => openTopUp(entry)}>
                          编辑
                        </button>
                        <button
                          type="button"
                          class="danger"
                          onClick={(event) =>
                            removeTopUp(entry.id, event.currentTarget)
                          }
                        >
                          删除
                        </button>
                      </div>
                    </li>
                  )}
                </For>
              </ul>
            </section>
          </Show>
          <Show when={balanceDetails()}>
            {(balance) => (
              <dl class="subscription-balance-details">
                <BalanceInfoRows balance={balance()} />
              </dl>
            )}
          </Show>
          <UsageWarnings warnings={warnings()} />
          <Show when={props.subscription.notes}>
            <div class="subscription-card-notes">
              <span>备注</span>
              <p>{props.subscription.notes}</p>
            </div>
          </Show>
        </div>
      </Show>

      <Show when={balanceEditOpen() && props.onManualBalanceSave} keyed>
        {(save) => (
          <BalanceEditDialog
            name={props.subscription.name}
            amount={balanceLabel().amount}
            currency={balanceLabel().currency}
            onClose={() => setBalanceEditOpen(false)}
            onSave={async (amount) => {
              await save(props.subscription.id, amount);
              batch(() => {
                query.clearBalanceResult();
                setSaveStatus("余额已更新");
              });
            }}
          />
        )}
      </Show>

      <Show when={topUpOpen()}>
        <div class="dialog-backdrop">
          <div
            class="dialog"
            role="dialog"
            aria-modal="true"
            aria-labelledby={props.subscription.id + "-top-up-dialog-title"}
            tabindex="-1"
            ref={topUpFocus.ref}
            onKeyDown={topUpFocus.onKeyDown}
          >
            <h2 id={props.subscription.id + "-top-up-dialog-title"}>
              {editingTopUp() ? "编辑充值记录" : "追加充值"}
            </h2>
            <form class="top-up-form" onSubmit={saveTopUp}>
              <label>
                充值金额 (¥)
                <input
                  aria-label="充值金额 (¥)"
                  type="number"
                  min="0"
                  step="0.01"
                  value={topUpAmount()}
                  onInput={(event) => setTopUpAmount(event.currentTarget.value)}
                />
              </label>
              <label>
                发生时间
                <input
                  aria-label="发生时间"
                  type="datetime-local"
                  value={topUpDate()}
                  onInput={(event) => setTopUpDate(event.currentTarget.value)}
                />
              </label>
              <Show when={topUpError()}>
                <p role="alert">{topUpError()}</p>
              </Show>
              <div class="form-actions">
                <button
                  type="button"
                  class="ghost"
                  onClick={() => setTopUpOpen(false)}
                >
                  取消
                </button>
                <button type="submit">保存</button>
              </div>
            </form>
          </div>
        </div>
      </Show>

      <Show when={deleteOpen()}>
        <div class="dialog-backdrop">
          <div
            class="dialog"
            role="dialog"
            aria-modal="true"
            tabindex="-1"
            ref={deleteFocus.ref}
            onKeyDown={deleteFocus.onKeyDown}
          >
            <h2>{deleteStep() === 1 ? "确认删除订阅" : "再次确认删除"}</h2>
            <p>
              {deleteStep() === 1
                ? `确定要删除订阅「${props.subscription.name}」吗？`
                : `删除后无法恢复「${props.subscription.name}」，确定继续吗？`}
            </p>
            <div class="form-actions">
              <button type="button" class="ghost" onClick={closeDelete}>
                取消
              </button>
              <Show
                when={deleteStep() === 1}
                fallback={
                  <button
                    type="button"
                    class="danger"
                    onClick={() => {
                      closeDelete();
                      props.onDelete(props.subscription.id);
                    }}
                  >
                    确认删除
                  </button>
                }
              >
                <button
                  type="button"
                  class="danger"
                  onClick={() => setDeleteStep(2)}
                >
                  继续删除
                </button>
              </Show>
            </div>
          </div>
        </div>
      </Show>

      <Show when={query.confirmOpen()}>
        <div class="dialog-backdrop">
          <div
            class="dialog"
            role="dialog"
            aria-modal="true"
            tabindex="-1"
            ref={confirmFocus.ref}
            onKeyDown={confirmFocus.onKeyDown}
          >
            <h2>再次查询确认</h2>
            <p>距上次查询不足 60 秒，确定要再次查询吗？</p>
            <div class="form-actions">
              <button
                type="button"
                class="ghost"
                onClick={() => query.setConfirmOpen(false)}
              >
                取消
              </button>
              <button type="button" onClick={query.handleConfirmQuery}>
                确认查询
              </button>
            </div>
          </div>
        </div>
      </Show>

      <Show when={canQueryModels()}>
        <ModelListDialog
          open={modelsOpen()}
          onOpenChange={setModelsOpen}
          subscriptionId={props.subscription.id}
        />
      </Show>
    </article>
  );
};
