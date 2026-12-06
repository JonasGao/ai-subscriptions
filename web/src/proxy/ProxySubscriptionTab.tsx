import {
  createEffect,
  createMemo,
  createSignal,
  For,
  Show,
  type Component,
} from "solid-js";
import { createDialogFocus } from "../lib/dialogFocus";
import {
  calculateProxyExpirationDate,
  getProxyDateNotice,
  getProxyTodayDate,
  isDateOnly,
  type ProxySubscriptionStatus,
} from "./dates";
import { TagInput } from "./TagInput";
import { ProxyTagManagerDialog } from "./ProxyTagManagerDialog";
import type {
  ProxySubscription,
  ProxySubscriptionFormData,
  ProxySubscriptionTag,
} from "./api";

// ProxySubscriptionTab is the SolidJS port of components/ProxySubscriptionTab.tsx
// (ADR-0009): CRUD over names, monthly price, optional expiration date, URL and
// notes, a manual status switch, and a proxy-only tag catalog.

const statusLabels: Record<ProxySubscriptionStatus, string> = {
  unused: "未使用",
  "in-use": "正在使用",
  expired: "已过期",
};
const statuses = Object.keys(statusLabels) as ProxySubscriptionStatus[];

const SORT_STORAGE_KEY = "proxySelectedSort";
const sortKeys = [
  "date",
  "expiration",
  "price",
  "name",
  "status",
  "status-reverse",
  "rating",
  "rating-reverse",
] as const;

type SortKey = (typeof sortKeys)[number];

function savedSortKey(): SortKey {
  try {
    const saved = window.localStorage.getItem(SORT_STORAGE_KEY);
    return sortKeys.find((key) => key === saved) ?? "date";
  } catch {
    return "date";
  }
}

const statusOrder: Record<ProxySubscriptionStatus, number> = {
  "in-use": 0,
  unused: 1,
  expired: 2,
};

function compareSubscriptions(
  a: ProxySubscription,
  b: ProxySubscription,
  sort: SortKey
) {
  const newestFirst = () => b.createdAt.localeCompare(a.createdAt);
  switch (sort) {
    case "name":
      return a.name.localeCompare(b.name);
    case "price":
      return b.monthlyPrice - a.monthlyPrice;
    case "expiration":
      return (b.expirationDate ?? "").localeCompare(a.expirationDate ?? "");
    case "status":
    case "status-reverse": {
      const difference = statusOrder[a.status] - statusOrder[b.status];
      return (sort === "status" ? difference : -difference) || newestFirst();
    }
    case "rating":
    case "rating-reverse": {
      if (a.rating == null || b.rating == null) {
        return (
          Number(a.rating == null) - Number(b.rating == null) || newestFirst()
        );
      }
      const difference = b.rating - a.rating;
      return (sort === "rating" ? difference : -difference) || newestFirst();
    }
    default:
      return newestFirst();
  }
}

function today() {
  return getProxyTodayDate();
}

function formatDate(value: string) {
  return new Intl.DateTimeFormat("zh-CN", {
    timeZone: "UTC",
    year: "numeric",
    month: "long",
    day: "numeric",
  }).format(new Date(`${value}T00:00:00Z`));
}

function money(value: number) {
  return `¥${value.toFixed(2)}`;
}

export interface ProxySubscriptionFormProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  subscription: ProxySubscription | null;
  tags: ProxySubscriptionTag[];
  onSubmit: (data: ProxySubscriptionFormData) => Promise<boolean>;
}

/**
 * ProxySubscriptionForm renders the create/edit dialog. It stays mounted while
 * closed so its controls exist for the surrounding page, but only the open
 * state is interactive.
 *
 * The pending tag text is committed on submit: a name typed into the tag box is
 * saved even when the user never pressed Enter (the behaviour the parity test
 * locks, carried over from the old form).
 */
export const ProxySubscriptionForm: Component<ProxySubscriptionFormProps> = (
  props
) => {
  const editing = () => props.subscription;
  const [name, setName] = createSignal("");
  const [monthlyPrice, setMonthlyPrice] = createSignal("0");
  const [expirationDate, setExpirationDate] = createSignal("");
  const [hasExpiration, setHasExpiration] = createSignal(true);
  const [website, setWebsite] = createSignal("");
  const [notes, setNotes] = createSignal("");
  const [status, setStatus] = createSignal<ProxySubscriptionStatus>("unused");
  const [tagNames, setTagNames] = createSignal<string[]>([]);
  const [pendingTagInput, setPendingTagInput] = createSignal("");
  const [dateMode, setDateMode] = createSignal<"expiration" | "duration">(
    "duration"
  );
  const [startDate, setStartDate] = createSignal(today());
  const [durationDays, setDurationDays] = createSignal("");
  const [error, setError] = createSignal<string | null>(null);
  const [submitting, setSubmitting] = createSignal(false);

  // Re-seed the fields whenever the dialog opens for a different record.
  let seededFor: string | null | undefined;
  createEffect(() => {
    if (!props.open) {
      seededFor = undefined;
      return;
    }
    const key = editing()?.id ?? null;
    if (seededFor === key) return;
    seededFor = key;
    const current = editing();
    if (current) {
      setName(current.name);
      setMonthlyPrice(String(current.monthlyPrice));
      setExpirationDate(current.expirationDate ?? "");
      setHasExpiration(!!current.expirationDate);
      setWebsite(current.website ?? "");
      setNotes(current.notes ?? "");
      setStatus(current.status);
      setTagNames(
        (current.tagIds ?? [])
          .map((id) => props.tags.find((tag) => tag.id === id)?.name)
          .filter((tagName): tagName is string => !!tagName)
      );
      setDateMode("expiration");
      setStartDate(today());
      setDurationDays("");
    } else {
      setName("");
      setMonthlyPrice("0");
      setExpirationDate("");
      setHasExpiration(true);
      setWebsite("");
      setNotes("");
      setStatus("unused");
      setTagNames([]);
      setDateMode("duration");
      setStartDate(today());
      setDurationDays("");
    }
    setError(null);
    setPendingTagInput("");
  });

  const calculatedExpiration = () => {
    const days = Number(durationDays());
    return dateMode() === "duration" &&
      isDateOnly(startDate()) &&
      /^\d+$/.test(durationDays()) &&
      days > 0
      ? calculateProxyExpirationDate(startDate(), days)
      : "";
  };

  const effectiveExpiration = (): string | undefined => {
    if (!hasExpiration()) return undefined;
    return dateMode() === "duration"
      ? calculatedExpiration() || undefined
      : expirationDate() || undefined;
  };

  const submit = async (event: Event) => {
    event.preventDefault();
    setError(null);
    if (!name().trim()) return setError("请输入代理订阅名称");
    if (
      !Number.isFinite(Number(monthlyPrice())) ||
      Number(monthlyPrice()) < 0
    ) {
      return setError("请输入有效的单月价格");
    }
    const expiration = effectiveExpiration();
    if (hasExpiration() && !expiration) {
      return setError(
        dateMode() === "duration" ? "请输入有效的订阅天数" : "请输入到期日期"
      );
    }

    setSubmitting(true);
    try {
      const pending = pendingTagInput().trim();
      const ok = await props.onSubmit({
        name: name().trim(),
        monthlyPrice: Number(monthlyPrice()),
        // An explicit empty string clears a stored date; omitting the key
        // would mean "leave unchanged" on the wire.
        expirationDate: expiration ?? "",
        website: website().trim() || undefined,
        notes: notes(),
        status: status() === editing()?.status ? undefined : status(),
        tagNames: pending
          ? Array.from(new Set([...tagNames(), pending]))
          : tagNames(),
      });
      if (ok) props.onOpenChange(false);
    } catch (submitError) {
      setError(submitError instanceof Error ? submitError.message : "保存失败");
    } finally {
      setSubmitting(false);
    }
  };

  const dialogFocus = createDialogFocus(() => props.onOpenChange(false));

  return (
    <Show when={props.open}>
      <div class="proxy-dialog-backdrop" role="presentation">
        <div
          class="proxy-dialog"
          role="dialog"
          aria-modal="true"
          tabindex="-1"
          ref={dialogFocus.ref}
          onKeyDown={dialogFocus.onKeyDown}
        >
          <header class="proxy-dialog-header">
            <h2>{editing() ? "编辑代理订阅" : "添加代理订阅"}</h2>
            <p class="tagline">记录代理服务的价格、到期日期和使用状态。</p>
          </header>
          <form onSubmit={submit} class="proxy-form">
            <label class="proxy-field" for="proxy-name">
              <span>名字</span>
              <input
                id="proxy-name"
                value={name()}
                maxlength={200}
                required
                onInput={(event) => setName(event.currentTarget.value)}
              />
            </label>

            <div class="proxy-grid">
              <label class="proxy-field" for="proxy-price">
                <span>单月价格（元）</span>
                <input
                  id="proxy-price"
                  type="number"
                  min="0"
                  step="0.01"
                  value={monthlyPrice()}
                  required
                  onInput={(event) =>
                    setMonthlyPrice(event.currentTarget.value)
                  }
                />
              </label>
              <label class="proxy-field" for="proxy-status">
                <span>状态</span>
                <select
                  id="proxy-status"
                  value={status()}
                  onChange={(event) =>
                    setStatus(
                      event.currentTarget.value as ProxySubscriptionStatus
                    )
                  }
                >
                  <For each={statuses}>
                    {(value) => (
                      <option value={value}>{statusLabels[value]}</option>
                    )}
                  </For>
                </select>
              </label>
            </div>

            <fieldset class="proxy-fieldset">
              <legend>有效期</legend>
              <label class="proxy-radio" for="proxy-has-expiration">
                <input
                  id="proxy-has-expiration"
                  type="radio"
                  name="proxy-has-expiration"
                  checked={hasExpiration()}
                  onChange={() => setHasExpiration(true)}
                />
                <span>设置到期日期</span>
              </label>
              <label class="proxy-radio" for="proxy-unlimited">
                <input
                  id="proxy-unlimited"
                  type="radio"
                  name="proxy-has-expiration"
                  checked={!hasExpiration()}
                  onChange={() => setHasExpiration(false)}
                />
                <span>无限期（按流量）</span>
              </label>

              <Show when={hasExpiration()}>
                <label class="proxy-radio" for="proxy-duration">
                  <input
                    id="proxy-duration"
                    type="radio"
                    name="proxy-date-mode"
                    checked={dateMode() === "duration"}
                    onChange={() => {
                      setDateMode("duration");
                      setStartDate(today());
                      setDurationDays("");
                    }}
                  />
                  <span>起始日期 + 可用天数</span>
                </label>
                <label class="proxy-radio" for="proxy-expiration">
                  <input
                    id="proxy-expiration"
                    type="radio"
                    name="proxy-date-mode"
                    checked={dateMode() === "expiration"}
                    onChange={() => setDateMode("expiration")}
                  />
                  <span>直接输入到期日期</span>
                </label>

                <Show
                  when={dateMode() === "duration"}
                  fallback={
                    <label class="proxy-field" for="proxy-expiration-date">
                      <span>到期日期</span>
                      <input
                        id="proxy-expiration-date"
                        type="date"
                        value={expirationDate()}
                        onInput={(event) =>
                          setExpirationDate(event.currentTarget.value)
                        }
                      />
                    </label>
                  }
                >
                  <div class="proxy-grid">
                    <label class="proxy-field" for="proxy-start">
                      <span>起始日期</span>
                      <input
                        id="proxy-start"
                        type="date"
                        value={startDate()}
                        onInput={(event) =>
                          setStartDate(event.currentTarget.value)
                        }
                      />
                    </label>
                    <label class="proxy-field" for="proxy-days">
                      <span>可用天数</span>
                      <input
                        id="proxy-days"
                        type="number"
                        min="1"
                        step="1"
                        placeholder="例如 30"
                        value={durationDays()}
                        onInput={(event) =>
                          setDurationDays(event.currentTarget.value)
                        }
                      />
                    </label>
                  </div>
                  <Show when={calculatedExpiration()}>
                    <p class="proxy-note">
                      到期日期：{formatDate(calculatedExpiration())}
                    </p>
                  </Show>
                </Show>
              </Show>
            </fieldset>

            <div class="proxy-field">
              <span>标签</span>
              <TagInput
                tags={props.tags}
                value={tagNames()}
                onChange={setTagNames}
                onPendingChange={setPendingTagInput}
                disabled={submitting()}
              />
            </div>

            <label class="proxy-field" for="proxy-website">
              <span>网站地址</span>
              <input
                id="proxy-website"
                type="url"
                placeholder="https://example.com"
                value={website()}
                onInput={(event) => setWebsite(event.currentTarget.value)}
              />
            </label>

            <label class="proxy-field" for="proxy-notes">
              <span>备注</span>
              <textarea
                id="proxy-notes"
                rows={4}
                maxlength={2000}
                value={notes()}
                onInput={(event) => setNotes(event.currentTarget.value)}
              />
            </label>

            <Show when={error()}>
              <p class="auth-error" role="alert">
                {error()}
              </p>
            </Show>

            <footer class="proxy-dialog-footer">
              <button
                type="button"
                class="ghost"
                onClick={() => props.onOpenChange(false)}
              >
                取消
              </button>
              <button type="submit" disabled={submitting()}>
                {submitting() ? "保存中..." : "保存"}
              </button>
            </footer>
          </form>
        </div>
      </div>
    </Show>
  );
};

const ProxySubscriptionCard: Component<{
  subscription: ProxySubscription;
  index: number;
  tags: ProxySubscriptionTag[];
  detailsExpanded: boolean;
  onToggleDetails: () => void;
  onRate: (rating: number | null) => Promise<boolean>;
  onEdit: () => void;
  onDelete: () => void;
}> = (props) => {
  const notice = () => getProxyDateNotice(props.subscription);
  const subscriptionTags = () =>
    (props.subscription.tagIds ?? [])
      .map((id) => props.tags.find((tag) => tag.id === id))
      .filter((tag): tag is ProxySubscriptionTag => !!tag);
  const detailsId = `proxy-details-${props.subscription.id}`;
  const [savingRating, setSavingRating] = createSignal(false);
  const rate = async (value: number | null) => {
    if (savingRating()) return;
    setSavingRating(true);
    try {
      await props.onRate(value);
    } finally {
      setSavingRating(false);
    }
  };

  return (
    <article class="proxy-row" role="row">
      <div class="proxy-cell proxy-cell-num" role="cell">
        <span class="proxy-row-num">{props.index}</span>
      </div>

      <div class="proxy-cell proxy-cell-service" role="cell">
        <h3>{props.subscription.name}</h3>
        <Show when={subscriptionTags().length > 0}>
          <p class="proxy-service-meta">
            <For each={subscriptionTags()}>
              {(tag) => <span class="proxy-tag">{tag.name}</span>}
            </For>
          </p>
        </Show>
      </div>

      <div class="proxy-cell proxy-cell-amount" role="cell">
        <span class="proxy-cell-label">月价</span>
        <span class="proxy-cell-money">
          {money(props.subscription.monthlyPrice)}
        </span>
      </div>

      <div class="proxy-cell proxy-cell-expiry" role="cell">
        <span class="proxy-cell-label">到期日期</span>
        <span class="proxy-cell-mono">
          {props.subscription.expirationDate ?? "无限期"}
        </span>
        <Show when={notice().kind === "remaining"}>
          <span class="proxy-notice">剩余 {notice().days} 天</span>
        </Show>
        <Show when={notice().kind === "today"}>
          <span class="proxy-notice proxy-notice-imminent">今天到期</span>
        </Show>
        <Show when={notice().kind === "overdue"}>
          <span class="proxy-notice proxy-notice-overdue">
            已逾期 {notice().days} 天
          </span>
        </Show>
      </div>

      <div class="proxy-cell proxy-cell-status" role="cell">
        <span class={`proxy-status proxy-status-${props.subscription.status}`}>
          {statusLabels[props.subscription.status]}
        </span>
      </div>

      <div class="proxy-cell proxy-cell-rating" role="cell">
        <div
          class="proxy-stars"
          role="group"
          aria-label={`${props.subscription.name}的评分`}
          aria-busy={savingRating()}
        >
          <For each={[1, 2, 3, 4, 5]}>
            {(star) => (
              <button
                type="button"
                aria-label={`评 ${star} 星`}
                aria-pressed={props.subscription.rating === star}
                aria-disabled={savingRating()}
                classList={{
                  "proxy-star-filled": star <= (props.subscription.rating ?? 0),
                }}
                onClick={() => void rate(star)}
              >
                <svg viewBox="0 0 24 24" aria-hidden="true">
                  <path d="m12 2.5 2.9 5.9 6.5 1-4.7 4.6 1.1 6.5-5.8-3.1-5.8 3.1 1.1-6.5-4.7-4.6 6.5-1z" />
                </svg>
              </button>
            )}
          </For>
        </div>
        <Show
          when={props.subscription.rating != null}
          fallback={<span class="proxy-unrated">未评分</span>}
        >
          <button
            type="button"
            class="proxy-clear-rating"
            aria-disabled={savingRating()}
            onClick={() => void rate(null)}
          >
            清除评分
          </button>
        </Show>
      </div>

      <div class="proxy-cell proxy-cell-actions" role="cell">
        <button
          type="button"
          class="ghost"
          title="编辑代理订阅"
          onClick={props.onEdit}
        >
          编辑
        </button>
        <button
          type="button"
          class="danger"
          title="删除代理订阅"
          onClick={props.onDelete}
        >
          删除
        </button>
        <Show when={props.subscription.website || props.subscription.notes}>
          <button
            type="button"
            class="ghost"
            aria-expanded={props.detailsExpanded}
            aria-controls={detailsId}
            onClick={props.onToggleDetails}
          >
            {props.detailsExpanded ? "收起详情" : "展开详情"}
          </button>
        </Show>
      </div>

      <Show when={props.subscription.website || props.subscription.notes}>
        <div
          class="proxy-row-details"
          role="cell"
          id={detailsId}
          hidden={!props.detailsExpanded}
        >
          <Show when={props.subscription.website}>
            {(site) => (
              <span class="proxy-detail-line">
                <span class="proxy-detail-key">网址</span>
                <a
                  href={site()}
                  target="_blank"
                  rel="noreferrer"
                  class="proxy-link"
                >
                  {site()}
                </a>
              </span>
            )}
          </Show>
          <Show when={props.subscription.notes}>
            {(value) => (
              <span class="proxy-detail-line">
                <span class="proxy-detail-key">备注</span>
                <span class="proxy-notes">{value()}</span>
              </span>
            )}
          </Show>
        </div>
      </Show>
    </article>
  );
};

export interface ProxySubscriptionTabProps {
  subscriptions: ProxySubscription[];
  tags: ProxySubscriptionTag[];
  loading: boolean;
  error: string | null;
  selectedStatus: string;
  onSelectedStatusChange: (value: string) => void;
  onCreate: (data: ProxySubscriptionFormData) => Promise<boolean>;
  onUpdate: (id: string, data: ProxySubscriptionFormData) => Promise<boolean>;
  onRate: (id: string, rating: number | null) => Promise<boolean>;
  onDelete: (id: string) => void;
  onRenameTag: (id: string, name: string) => Promise<ProxySubscriptionTag>;
  onDeleteTag: (id: string) => Promise<void>;
  confirmDelete?: (message: string) => boolean;
}

/**
 * ProxySubscriptionTab renders the page body. Data loading lives in the page so
 * the tab stays a pure view over props — the old component fetched on mount,
 * but the Solid page owns fetching once for the whole route.
 */
export const ProxySubscriptionTab: Component<ProxySubscriptionTabProps> = (
  props
) => {
  const [sortKey, setSortKey] = createSignal<SortKey>(savedSortKey());
  const selectSort = (key: SortKey) => {
    setSortKey(key);
    try {
      window.localStorage.setItem(SORT_STORAGE_KEY, key);
    } catch {
      // Sorting remains available when the browser blocks storage.
    }
  };
  const [formOpen, setFormOpen] = createSignal(false);
  const [editing, setEditing] = createSignal<ProxySubscription | null>(null);
  const [expandedDetails, setExpandedDetails] = createSignal(new Set<string>());

  const visibleSubscriptions = createMemo(() =>
    props.subscriptions.filter(
      (item) =>
        props.selectedStatus === "all" || item.status === props.selectedStatus
    )
  );
  const subscriptionsById = createMemo(
    () => new Map(visibleSubscriptions().map((item) => [item.id, item]))
  );
  const sortedIds = createMemo(() =>
    [...visibleSubscriptions()]
      .sort((a, b) => compareSubscriptions(a, b, sortKey()))
      .map((item) => item.id)
  );
  const visibleDetails = createMemo(() =>
    visibleSubscriptions().filter((item) => item.website || item.notes)
  );
  const allDetailsExpanded = () =>
    visibleDetails().length > 0 &&
    visibleDetails().every((item) => expandedDetails().has(item.id));
  const toggleDetails = (id: string) => {
    const next = new Set(expandedDetails());
    if (next.has(id)) next.delete(id);
    else next.add(id);
    setExpandedDetails(next);
  };
  const toggleAllDetails = () =>
    setExpandedDetails(
      allDetailsExpanded()
        ? new Set<string>()
        : new Set(visibleDetails().map((item) => item.id))
    );

  const sortHeader = (key: "status" | "rating", label: string) => {
    const reverse = `${key}-reverse` as const;
    const direction = () => {
      if (sortKey() === reverse)
        return key === "status" ? "descending" : "ascending";
      if (sortKey() === key)
        return key === "status" ? "ascending" : "descending";
    };
    return (
      <span
        class="proxy-hcell proxy-h-sort"
        role="columnheader"
        aria-sort={direction()}
      >
        <button
          type="button"
          aria-label={`按${label}排序`}
          onClick={() => selectSort(sortKey() === key ? reverse : key)}
        >
          {label}
          <Show when={direction()}>
            <svg
              viewBox="0 0 12 12"
              aria-hidden="true"
              classList={{ "proxy-sort-down": direction() === "descending" }}
            >
              <path d="M6 10V2M2.5 5.5 6 2l3.5 3.5" />
            </svg>
          </Show>
        </button>
      </span>
    );
  };

  const totalPrice = createMemo(() =>
    visibleSubscriptions().reduce((sum, item) => sum + item.monthlyPrice, 0)
  );

  const inUseCount = createMemo(
    () =>
      visibleSubscriptions().filter((item) => item.status === "in-use").length
  );
  const expiringCount = createMemo(
    () =>
      visibleSubscriptions().filter((item) => {
        const kind = getProxyDateNotice(item).kind;
        return kind === "today" || kind === "remaining";
      }).length
  );

  const submit = async (data: ProxySubscriptionFormData) => {
    const current = editing();
    return current ? props.onUpdate(current.id, data) : props.onCreate(data);
  };

  const remove = (subscription: ProxySubscription) => {
    const confirmFn =
      props.confirmDelete ?? ((message: string) => window.confirm(message));
    if (!confirmFn("确定删除这个代理订阅吗？")) return;
    props.onDelete(subscription.id);
  };

  return (
    <section class="proxy-tab">
      <header class="proxy-tab-header">
        <div class="proxy-heading">
          <h1>代理订阅台账</h1>
          <div class="proxy-tab-actions">
            <ProxyTagManagerDialog
              tags={props.tags}
              subscriptions={props.subscriptions}
              onRename={props.onRenameTag}
              onDelete={props.onDeleteTag}
            />
            <button
              type="button"
              onClick={() => {
                setEditing(null);
                setFormOpen(true);
              }}
            >
              添加代理订阅
            </button>
          </div>
        </div>
      </header>

      <section class="proxy-stats" aria-label="代理订阅统计">
        <div class="proxy-stat">
          <h2>记录条数</h2>
          <p class="proxy-stat-value">{visibleSubscriptions().length}</p>
        </div>
        <div class="proxy-stat">
          <h2>月价合计</h2>
          <p class="proxy-stat-value">{money(totalPrice())}</p>
        </div>
        <div class="proxy-stat">
          <h2>正在使用</h2>
          <p class="proxy-stat-value">{inUseCount()}</p>
        </div>
        <div class="proxy-stat">
          <h2>即将到期</h2>
          <p class="proxy-stat-value">{expiringCount()}</p>
        </div>
      </section>

      <section class="proxy-filters" aria-label="筛选">
        <label class="proxy-field" for="proxy-status-filter">
          <span>状态</span>
          <select
            id="proxy-status-filter"
            value={props.selectedStatus}
            onChange={(event) => {
              setExpandedDetails(new Set<string>());
              props.onSelectedStatusChange(event.currentTarget.value);
            }}
          >
            <option value="all">全部状态</option>
            <For each={statuses}>
              {(value) => <option value={value}>{statusLabels[value]}</option>}
            </For>
          </select>
        </label>
        <label class="proxy-field" for="proxy-sort">
          <span>排序</span>
          <select
            id="proxy-sort"
            value={sortKey()}
            onChange={(event) =>
              selectSort(event.currentTarget.value as SortKey)
            }
          >
            <option value="date">录入时间（新到旧）</option>
            <option value="expiration">到期日期（晚到早）</option>
            <option value="price">月价（高到低）</option>
            <option value="name">名称（A-Z）</option>
            <option value="status">状态（正在使用优先）</option>
            <option value="status-reverse">状态（已过期优先）</option>
            <option value="rating">评分（高到低）</option>
            <option value="rating-reverse">评分（低到高）</option>
          </select>
        </label>
        <Show when={visibleDetails().length > 0}>
          <button
            type="button"
            class="ghost proxy-toggle-all-details"
            onClick={toggleAllDetails}
          >
            {allDetailsExpanded() ? "收起全部详情" : "展开全部详情"}
          </button>
        </Show>
      </section>

      <Show when={props.error}>
        <p class="auth-error" role="alert">
          {props.error}
        </p>
      </Show>

      <Show when={!props.loading} fallback={<p class="loading">加载中...</p>}>
        <Show
          when={visibleSubscriptions().length > 0}
          fallback={<p class="proxy-empty">暂无代理订阅</p>}
        >
          <section class="proxy-list" role="table" aria-label="代理订阅台账">
            <div class="proxy-list-header" role="row">
              <span class="proxy-hcell proxy-h-num" role="columnheader">
                序号
              </span>
              <span class="proxy-hcell" role="columnheader">
                服务 / 标签
              </span>
              <span class="proxy-hcell proxy-h-amt" role="columnheader">
                月价
              </span>
              <span class="proxy-hcell" role="columnheader">
                到期 / 提醒
              </span>
              {sortHeader("status", "状态")}
              {sortHeader("rating", "评分")}
              <span class="proxy-hcell proxy-h-actions" role="columnheader">
                操作
              </span>
            </div>
            <For each={sortedIds()}>
              {(id, index) => (
                <Show when={subscriptionsById().get(id)}>
                  {(subscription) => (
                    <ProxySubscriptionCard
                      subscription={subscription()}
                      index={index() + 1}
                      tags={props.tags}
                      detailsExpanded={expandedDetails().has(id)}
                      onToggleDetails={() => toggleDetails(id)}
                      onRate={(rating) => props.onRate(id, rating)}
                      onEdit={() => {
                        setEditing(subscription());
                        setFormOpen(true);
                      }}
                      onDelete={() => remove(subscription())}
                    />
                  )}
                </Show>
              )}
            </For>
          </section>
        </Show>
      </Show>

      <ProxySubscriptionForm
        open={formOpen()}
        onOpenChange={setFormOpen}
        subscription={editing()}
        tags={props.tags}
        onSubmit={submit}
      />
    </section>
  );
};
