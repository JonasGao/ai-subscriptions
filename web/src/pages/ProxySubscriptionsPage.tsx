import { createSignal, onCleanup, onMount, type Component } from "solid-js";
import { MainPageShell } from "../components/MainPageShell";
import {
  createProxySubscription,
  deleteProxySubscription,
  deleteProxyTag,
  listProxySubscriptions,
  listProxyTags,
  renameProxyTag,
  updateProxySubscription,
  type ProxySubscription,
  type ProxySubscriptionFormData,
  type ProxySubscriptionTag,
} from "../proxy/api";
import { ProxySubscriptionTab } from "../proxy/ProxySubscriptionTab";
import { getProxyTodayDate, nextProxyMidnight } from "../proxy/dates";

// ProxySubscriptionsPage is the SolidJS port of app/proxy-subscriptions/page.tsx:
// the route owns data loading and mutation, the tab renders it.

const SELECTED_STATUS_KEY = "proxySelectedStatus";

export const ProxySubscriptionsPage: Component = () => {
  const [subscriptions, setSubscriptions] = createSignal<ProxySubscription[]>(
    []
  );
  const [tags, setTags] = createSignal<ProxySubscriptionTag[]>([]);
  const [selectedStatus, setSelectedStatus] = createSignal("all");
  const [loading, setLoading] = createSignal(true);
  const [error, setError] = createSignal<string | null>(null);
  const [refreshError, setRefreshError] = createSignal<string | null>(null);
  let subscriptionVersion = 0;

  const message = (value: unknown) =>
    value instanceof Error ? value.message : "加载失败";

  const loadTags = async () => {
    try {
      setTags(await listProxyTags());
    } catch (tagError) {
      setError(message(tagError));
    }
  };

  onMount(() => {
    const stored = window.localStorage?.getItem(SELECTED_STATUS_KEY);
    if (stored) setSelectedStatus(stored);

    let active = true;
    let loadedDate: string | undefined;
    let midnightTimer: number;
    let refreshPending = false;
    const refresh = async () => {
      if (refreshPending || loadedDate === getProxyTodayDate()) return;
      refreshPending = true;
      const requestDate = getProxyTodayDate();
      const version = subscriptionVersion;
      try {
        const items = await listProxySubscriptions();
        if (!active) return;
        if (version === subscriptionVersion) {
          setSubscriptions(items);
          loadedDate = requestDate;
          setRefreshError(null);
        }
      } catch (loadError) {
        if (active) setRefreshError(message(loadError));
      } finally {
        refreshPending = false;
        if (active) {
          setLoading(false);
          scheduleRefresh();
        }
      }
    };
    const scheduleRefresh = () => {
      window.clearTimeout(midnightTimer);
      const delay =
        loadedDate === getProxyTodayDate()
          ? nextProxyMidnight() - Date.now()
          : 5000;
      midnightTimer = window.setTimeout(
        () => void refresh(),
        Math.max(0, delay)
      );
    };
    const onVisible = () => {
      if (document.visibilityState === "visible") void refresh();
    };
    document.addEventListener("visibilitychange", onVisible);
    onCleanup(() => {
      active = false;
      window.clearTimeout(midnightTimer);
      document.removeEventListener("visibilitychange", onVisible);
    });
    void refresh();
    void loadTags();
  });

  const selectStatus = (value: string) => {
    setSelectedStatus(value);
    window.localStorage?.setItem(SELECTED_STATUS_KEY, value);
  };

  const create = async (data: ProxySubscriptionFormData) => {
    setError(null);
    try {
      const created = await createProxySubscription(data);
      subscriptionVersion++;
      setSubscriptions((items) => [...items, created]);
      await loadTags();
      return true;
    } catch (createError) {
      setError(message(createError));
      return false;
    }
  };

  const update = async (
    id: string,
    data: Partial<ProxySubscriptionFormData> & { rating?: number | null }
  ) => {
    setError(null);
    try {
      const updated = await updateProxySubscription(id, data);
      subscriptionVersion++;
      setSubscriptions((items) =>
        items.map((item) => (item.id === updated.id ? updated : item))
      );
      if (data.tagNames) await loadTags();
      return true;
    } catch (updateError) {
      setError(message(updateError));
      return false;
    }
  };

  const remove = async (id: string) => {
    setError(null);
    try {
      await deleteProxySubscription(id);
      subscriptionVersion++;
      setSubscriptions((items) => items.filter((item) => item.id !== id));
    } catch (deleteError) {
      setError(message(deleteError));
    }
  };

  const renameTag = async (id: string, name: string) => {
    const renamed = await renameProxyTag(id, name);
    setTags((items) => items.map((item) => (item.id === id ? renamed : item)));
    return renamed;
  };

  const removeTag = async (id: string) => {
    await deleteProxyTag(id);
    subscriptionVersion++;
    setTags((items) => items.filter((item) => item.id !== id));
    setSubscriptions((items) =>
      items.map((item) => ({
        ...item,
        tagIds: (item.tagIds ?? []).filter((tagId) => tagId !== id),
      }))
    );
  };

  return (
    <MainPageShell activePage="proxy-subscriptions">
      <main class="proxy-page">
        <ProxySubscriptionTab
          subscriptions={subscriptions()}
          tags={tags()}
          loading={loading()}
          error={error() ?? refreshError()}
          selectedStatus={selectedStatus()}
          onSelectedStatusChange={selectStatus}
          onCreate={create}
          onUpdate={update}
          onRate={(id, rating) => update(id, { rating })}
          onDelete={(id) => void remove(id)}
          onRenameTag={renameTag}
          onDeleteTag={removeTag}
        />
      </main>
    </MainPageShell>
  );
};
