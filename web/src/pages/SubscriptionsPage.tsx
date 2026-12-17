import {
  createMemo,
  createSignal,
  For,
  onMount,
  Show,
  type Component,
} from "solid-js";
import { CloseIcon } from "../components/icons.tsx";
import { createStore, reconcile } from "solid-js/store";
import { useNavigate } from "@solidjs/router";
import { useAuth } from "../auth/AuthProvider";
import { MainPageShell } from "../components/MainPageShell";
import { StatsCards } from "../components/StatsCards";
import { SubscriptionCard } from "../components/SubscriptionCard";
import { SubscriptionForm } from "../components/SubscriptionForm";
import { TimetableHeader } from "../components/TimetableHeader";
import {
  DragDropProvider,
  DragDropSensors,
  SortableProvider,
  closestCenter,
  type DragEvent,
} from "@thisbeyond/solid-dnd";
import {
  createSubscription,
  deleteSubscription,
  fetchCategories,
  fetchProviders,
  fetchSubscriptions,
  fetchTags,
  createTopUp,
  updateTopUp,
  deleteTopUp,
  reorderSubscriptions,
  toggleScheduleExhausted,
  updateSubscription,
} from "../subscriptions/api";
import type {
  Provider,
  Subscription,
  SubscriptionFormData,
  SubscriptionStatus,
  Tag,
  TopUpChange,
} from "../subscriptions/types";

const SELECTED_CATEGORY_KEY = "selectedCategory";
const SELECTED_STATUSES_KEY = "selectedStatuses";

const STATUS_OPTIONS: Array<{ value: SubscriptionStatus; label: string }> = [
  { value: "active", label: "活跃" },
  { value: "paused", label: "暂停" },
  { value: "cancelled", label: "已取消" },
];

/** readStoredFilter restores a filter exactly like the old list page did. */
function readStoredCategory(): string {
  try {
    return window.localStorage?.getItem(SELECTED_CATEGORY_KEY) || "all";
  } catch {
    return "all";
  }
}

function readStoredStatuses(): SubscriptionStatus[] {
  try {
    const raw = window.localStorage?.getItem(SELECTED_STATUSES_KEY);
    if (!raw) return [];
    const parsed: unknown = JSON.parse(raw);
    if (!Array.isArray(parsed)) return [];
    return parsed.filter((value): value is SubscriptionStatus =>
      STATUS_OPTIONS.some((option) => option.value === value)
    );
  } catch {
    return [];
  }
}

/**
 * SubscriptionsPage is the real list page: it renders the API's subscriptions
 * through SubscriptionCard, and owns create/edit/pause/delete. The auth shell
 * (session gate, logout) stays here until the page-shell ticket (#40).
 */
export const SubscriptionsPage: Component = () => {
  const auth = useAuth();
  const navigate = useNavigate();

  // A store (not a signal) keeps list updates identity-stable: reconcile
  // merges by id in place, so replacing a subscription never remounts its card
  // and re-fires the mount query (#34). A plain signal array would.
  const [subscriptions, setSubscriptions] = createStore<Subscription[]>([]);
  const [categories, setCategories] = createSignal<string[]>([]);
  const [tags, setTags] = createSignal<Tag[]>([]);
  const [providers, setProviders] = createSignal<Provider[]>([]);
  const [loading, setLoading] = createSignal(true);
  const [errorMessage, setErrorMessage] = createSignal<string | null>(null);
  const [formOpen, setFormOpen] = createSignal(false);
  const [editing, setEditing] = createSignal<Subscription | null>(null);
  const [selectedCategory, setSelectedCategory] =
    createSignal(readStoredCategory());
  const [selectedStatuses, setSelectedStatuses] =
    createSignal<SubscriptionStatus[]>(readStoredStatuses());
  const [search, setSearch] = createSignal("");
  const [expandedDetails, setExpandedDetails] = createSignal(new Set<string>());
  const [detailsAvailable, setDetailsAvailable] = createStore<
    Record<string, true | undefined>
  >({});

  const loadData = async () => {
    try {
      setLoading(true);
      // Providers load together with the subscriptions: the cards decide their
      // query affordances from the catalog, so it must be present on first
      // render (and the card auto-query fires from it).
      const [subs, cats, catalog, providerCatalog] = await Promise.all([
        fetchSubscriptions(),
        fetchCategories(),
        fetchTags(),
        fetchProviders().catch(() => [] as Provider[]),
      ]);
      setSubscriptions(reconcile(subs, { key: "id" }));
      setCategories(cats);
      setTags(catalog);
      setProviders(providerCatalog);
    } catch {
      setErrorMessage("加载订阅失败，请刷新页面");
    } finally {
      setLoading(false);
    }
  };

  onMount(loadData);

  const refreshTags = async (): Promise<boolean> => {
    try {
      setTags(await fetchTags());
      return true;
    } catch {
      return false;
    }
  };

  const visibleSubscriptions = createMemo(() =>
    subscriptions
      .filter((subscription) => {
        const query = search().trim().toLowerCase();
        const searchMatch =
          query === "" ||
          subscription.name.toLowerCase().includes(query) ||
          subscription.provider.toLowerCase().includes(query) ||
          (subscription.providerCustom ?? "").toLowerCase().includes(query);
        const categoryMatch =
          selectedCategory() === "all" ||
          subscription.category === selectedCategory();
        const statusMatch =
          selectedStatuses().length === 0 ||
          selectedStatuses().includes(subscription.status);
        return searchMatch && categoryMatch && statusMatch;
      })
      .sort((a, b) => (a.sortOrder ?? 0) - (b.sortOrder ?? 0))
  );

  const visibleDetails = createMemo(() =>
    visibleSubscriptions()
      .map((subscription) => subscription.id)
      .filter((id) => detailsAvailable[id])
  );
  const allDetailsExpanded = () =>
    visibleDetails().length > 0 &&
    visibleDetails().every((id) => expandedDetails().has(id));
  const updateExpandedDetails = (ids: string[], expand: boolean) => {
    setExpandedDetails((current) => {
      const next = new Set(current);
      for (const id of ids) {
        if (expand) next.add(id);
        else next.delete(id);
      }
      return next;
    });
  };

  const handleCategoryChange = (category: string) => {
    setSelectedCategory(category);
    try {
      window.localStorage?.setItem(SELECTED_CATEGORY_KEY, category);
    } catch {
      // Private mode / storage disabled: filtering still works for this visit.
    }
  };

  const toggleStatus = (status: SubscriptionStatus) => {
    const next = selectedStatuses().includes(status)
      ? selectedStatuses().filter((value) => value !== status)
      : [...selectedStatuses(), status];
    setSelectedStatuses(next);
    try {
      window.localStorage?.setItem(SELECTED_STATUSES_KEY, JSON.stringify(next));
    } catch {
      // See handleCategoryChange.
    }
  };

  /** Empty-state recovery: no matches is a filter problem, not data loss. */
  const clearFilters = () => {
    handleCategoryChange("all");
    setSelectedStatuses([]);
    try {
      window.localStorage?.setItem(SELECTED_STATUSES_KEY, "[]");
    } catch {
      // See handleCategoryChange.
    }
    setSearch("");
  };

  const handleLogout = async () => {
    await auth.logout();
    navigate("/login", { replace: true });
  };

  const openCreate = () => {
    setEditing(null);
    setFormOpen(true);
  };

  const openEdit = (subscription: Subscription) => {
    setEditing(subscription);
    setFormOpen(true);
  };

  const handleSubmit = async (data: SubscriptionFormData): Promise<boolean> => {
    setErrorMessage(null);
    try {
      if (editing()) {
        const updated = await updateSubscription(editing()!.id, data);
        setSubscriptions(
          reconcile(
            subscriptions.map((item) =>
              item.id === updated.id ? updated : item
            ),
            { key: "id" }
          )
        );
      } else {
        const created = await createSubscription(data);
        setSubscriptions(reconcile([...subscriptions, created], { key: "id" }));
        if (!categories().includes(created.category)) {
          setCategories((previous) => [...previous, created.category]);
        }
      }
      if (!(await refreshTags())) {
        setErrorMessage("订阅已保存，但标签列表刷新失败，请刷新页面");
      }
      return true;
    } catch (error) {
      setErrorMessage(error instanceof Error ? error.message : "保存失败");
      return false;
    }
  };

  const handleStatusChange = async (
    id: string,
    status: "active" | "paused"
  ) => {
    const original = subscriptions.find((item) => item.id === id);
    if (!original) return;

    setSubscriptions(
      reconcile(
        subscriptions.map((item) =>
          item.id === id ? { ...item, status } : item
        ),
        { key: "id" }
      )
    );

    try {
      await updateSubscription(id, { status });
    } catch {
      setSubscriptions(
        reconcile(
          subscriptions.map((item) => (item.id === id ? original : item)),
          { key: "id" }
        )
      );
      setErrorMessage("状态切换失败，请重试");
    }
  };

  // Merge the saved subscription in place so the list updates without
  // refetching or remounting the card and restarting its query.
  const handleSubscriptionUpdate = (updated: Subscription) => {
    setSubscriptions(
      reconcile(
        subscriptions.map((item) => (item.id === updated.id ? updated : item)),
        { key: "id" }
      )
    );
  };

  const handleManualBalanceSave = async (id: string, balance: number) => {
    handleSubscriptionUpdate(await updateSubscription(id, { balance }));
  };

  const handleTopUpChange = async (
    subscriptionId: string,
    change: TopUpChange
  ): Promise<Subscription> => {
    let updated: Subscription;
    switch (change.operation) {
      case "create":
        updated = await createTopUp(
          subscriptionId,
          change.amount,
          change.occurredAt
        );
        break;
      case "update":
        updated = await updateTopUp(
          subscriptionId,
          change.topUpId,
          change.amount,
          change.occurredAt
        );
        break;
      case "delete":
        updated = await deleteTopUp(subscriptionId, change.topUpId);
        break;
    }
    handleSubscriptionUpdate(updated);
    return updated;
  };

  // Balance query writes the new amount back server-side (ADR-0016); merge it
  // into the list so the card and stats reflect the change without a refresh.
  const handleBalanceUpdate = (
    id: string,
    balance: number,
    currency: string
  ) => {
    setSubscriptions(
      reconcile(
        subscriptions.map((item) =>
          item.id === id
            ? { ...item, balance, balanceCurrency: currency }
            : item
        ),
        { key: "id" }
      )
    );
  };

  const handleScheduleToggle = async (
    id: string,
    scheduleId: string,
    exhausted: boolean
  ) => {
    try {
      const updated = await toggleScheduleExhausted(id, scheduleId, exhausted);
      setSubscriptions(
        reconcile(
          subscriptions.map((item) =>
            item.id === updated.id ? updated : item
          ),
          { key: "id" }
        )
      );
    } catch {
      setErrorMessage("重置计划切换失败，请重试");
    }
  };

  const handleDelete = async (id: string) => {
    try {
      await deleteSubscription(id);
      updateExpandedDetails([id], false);
      setSubscriptions(
        reconcile(
          subscriptions.filter((item) => item.id !== id),
          { key: "id" }
        )
      );
    } catch {
      setErrorMessage("删除订阅失败，请重试");
    }
  };

  const handleReorder = async (event: DragEvent) => {
    const { draggable, droppable } = event;
    if (!droppable || draggable.id === droppable.id) return;

    const sorted = visibleSubscriptions();
    const from = sorted.findIndex((sub) => sub.id === String(draggable.id));
    const to = sorted.findIndex((sub) => sub.id === String(droppable.id));
    if (from === -1 || to === -1) return;

    const reordered = [...sorted];
    const [moved] = reordered.splice(from, 1);
    reordered.splice(to, 0, moved);
    const newOrder = reordered.map((sub) => sub.id);

    try {
      const updated = await reorderSubscriptions(newOrder);
      setSubscriptions(reconcile(updated, { key: "id" }));
    } catch {
      setErrorMessage("拖拽排序失败，请重试");
    }
  };

  return (
    <MainPageShell activePage="subscriptions">
      <main class="subscriptions-page">
        <header class="subscriptions-header">
          <h1>订阅台账</h1>
          <p class="tagline">已登录：{auth.session()?.user.name ?? ""}</p>
          <div class="subscriptions-toolbar">
            <input
              class="subscription-search"
              type="search"
              placeholder="搜索订阅"
              aria-label="搜索订阅"
              value={search()}
              onInput={(event) => setSearch(event.currentTarget.value)}
            />
            <button type="button" onClick={openCreate}>
              添加订阅
            </button>
            <button type="button" class="ghost" onClick={handleLogout}>
              退出登录
            </button>
          </div>
        </header>

        <Show when={errorMessage()}>
          <div class="error-banner" role="alert">
            <span>{errorMessage()}</span>
            <button
              type="button"
              class="ghost"
              aria-label="关闭错误提示"
              onClick={() => setErrorMessage(null)}
            >
              <CloseIcon />
            </button>
          </div>
        </Show>

        <Show when={!loading()} fallback={<p class="loading">加载中...</p>}>
          <StatsCards subscriptions={visibleSubscriptions()} />

          <section class="filter-bar" aria-label="筛选">
            <label class="category-filter">
              <span>分类</span>
              <select
                aria-label="分类筛选"
                value={selectedCategory()}
                onChange={(event) =>
                  handleCategoryChange(event.currentTarget.value)
                }
              >
                <option value="all">全部分类</option>
                <For each={categories()}>
                  {(category) => <option value={category}>{category}</option>}
                </For>
              </select>
            </label>
            <fieldset class="status-filter">
              <legend>状态筛选</legend>
              <For each={STATUS_OPTIONS}>
                {(option) => (
                  <label>
                    <input
                      type="checkbox"
                      checked={selectedStatuses().includes(option.value)}
                      onChange={() => toggleStatus(option.value)}
                    />
                    {option.label}
                  </label>
                )}
              </For>
            </fieldset>
            <Show when={visibleDetails().length > 0}>
              <button
                type="button"
                class="ghost"
                onClick={() =>
                  updateExpandedDetails(visibleDetails(), !allDetailsExpanded())
                }
              >
                {allDetailsExpanded() ? "收起全部详情" : "展开全部详情"}
              </button>
            </Show>
            <Show when={visibleSubscriptions().length > 0}>
              <details class="quota-help">
                <summary>额度怎么看</summary>
                <p>
                  以 OpenCode Go 为例，每月已用 93%，表示这期月额度还剩
                  7%。展开详情可查看下次重置时间。
                </p>
              </details>
            </Show>
          </section>

          <Show
            when={visibleSubscriptions().length > 0}
            fallback={
              <Show
                when={subscriptions.length > 0}
                fallback={
                  <p class="empty-state">
                    还没有订阅，点击「添加订阅」开始记录。
                  </p>
                }
              >
                <div class="empty-state empty-state-filtered">
                  <p>没有符合条件的订阅。</p>
                  <button type="button" class="ghost" onClick={clearFilters}>
                    清除筛选
                  </button>
                </div>
              </Show>
            }
          >
            <DragDropProvider
              collisionDetector={closestCenter}
              onDragEnd={handleReorder}
            >
              <DragDropSensors />
              <SortableProvider
                ids={visibleSubscriptions().map((sub) => sub.id)}
              >
                <section
                  class="subscription-list"
                  role="table"
                  aria-label="订阅台账"
                >
                  <TimetableHeader />
                  <For each={visibleSubscriptions()}>
                    {(subscription, index) => (
                      <SubscriptionCard
                        subscription={subscription}
                        index={index() + 1}
                        tags={tags()}
                        providers={providers()}
                        detailsExpanded={expandedDetails().has(subscription.id)}
                        onToggleDetails={() =>
                          updateExpandedDetails(
                            [subscription.id],
                            !expandedDetails().has(subscription.id)
                          )
                        }
                        onDetailsAvailable={(id, available) =>
                          setDetailsAvailable(id, available ? true : undefined)
                        }
                        onEdit={openEdit}
                        onDelete={handleDelete}
                        onStatusChange={handleStatusChange}
                        onBalanceUpdate={handleBalanceUpdate}
                        onManualBalanceSave={handleManualBalanceSave}
                        onSubscriptionUpdate={handleSubscriptionUpdate}
                        onTopUpChange={(change) =>
                          handleTopUpChange(subscription.id, change)
                        }
                        onScheduleToggle={handleScheduleToggle}
                      />
                    )}
                  </For>
                </section>
              </SortableProvider>
            </DragDropProvider>
          </Show>
        </Show>

        <Show when={formOpen()}>
          <SubscriptionForm
            open={formOpen()}
            onOpenChange={setFormOpen}
            subscription={editing()}
            categories={categories()}
            tags={tags()}
            providers={providers()}
            onSubmit={handleSubmit}
          />
        </Show>
      </main>
    </MainPageShell>
  );
};
