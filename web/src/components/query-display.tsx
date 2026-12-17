// Port of components/subscription-card/balance-display.tsx and the usage
// rendering the card needs: balance rows, the one-time balance line with its
// previous-value comparison, and the usage window list.

import { For, Show, type Component } from "solid-js";
import type {
  BalanceInfo,
  BalanceResult,
  Subscription,
  UsageWindow,
} from "../subscriptions/types";
import { formatBalance, getProviderCurrency } from "../subscriptions/format";
import {
  getAmountPercent,
  getProgressTier,
  getUsagePercent,
} from "../subscriptions/usage";

/**
 * Amount rows must hold numeric strings. formatBalance coerces a non-numeric
 * value to 0, so a relay's plan-name string once put in `total` rendered a
 * misleading "¥0.00" instead of nothing. Hide such rows rather than lying.
 */
function isNumericAmount(value: string | null): value is string {
  return value !== null && Number.isFinite(parseFloat(value));
}

export function hasBalanceDetails(balance: BalanceResult): boolean {
  return balance.balanceInfos.some(
    (info) =>
      isNumericAmount(info.total) ||
      info.toppedUp !== null ||
      info.granted !== null ||
      info.used !== null ||
      info.frozen !== null ||
      Boolean(info.extras?.length)
  );
}

/** BalanceInfoRows renders the non-null amount lines of a balance result. */
export const BalanceInfoRows: Component<{ balance: BalanceResult }> = (
  props
) => (
  <For each={props.balance.balanceInfos}>
    {(info: BalanceInfo) => (
      <>
        <Show when={isNumericAmount(info.total)}>
          <div class="balance-row">
            <dt>总额度</dt>
            <dd>{formatBalance(info.total!, info.currency)}</dd>
          </div>
        </Show>
        <Show when={info.toppedUp !== null}>
          <div class="balance-row">
            <dt>充值余额</dt>
            <dd>{formatBalance(info.toppedUp!, info.currency)}</dd>
          </div>
        </Show>
        <Show when={info.granted !== null}>
          <div class="balance-row">
            <dt>赠送额度</dt>
            <dd>{formatBalance(info.granted!, info.currency)}</dd>
          </div>
        </Show>
        <Show when={info.used !== null}>
          <div class="balance-row">
            <dt>已使用</dt>
            <dd>{formatBalance(info.used!, info.currency)}</dd>
          </div>
        </Show>
        <Show when={info.frozen !== null}>
          <div class="balance-row">
            <dt>冻结金额</dt>
            <dd>{formatBalance(info.frozen!, info.currency)}</dd>
          </div>
        </Show>
        <For each={info.extras ?? []}>
          {(extra) => (
            <div class="balance-row">
              <dt>{extra.label}</dt>
              <dd>{extra.value}</dd>
            </div>
          )}
        </For>
      </>
    )}
  </For>
);

/**
 * oneTimeBalance renders the persisted balance unless a live query just
 * replaced it, in which case the previous amount is shown in parentheses —
 * only when the two differ.
 */
export function oneTimeBalance(
  subscription: Subscription,
  balance: BalanceResult | null,
  previousBalance: { amount: number; currency: string } | null
): {
  text: string;
  previous: string | null;
  amount: number | null;
  currency: string;
} {
  const currency =
    balance?.balanceInfos[0]?.currency ??
    subscription.balanceCurrency ??
    getProviderCurrency(subscription.provider);

  const first = balance?.balanceInfos[0];
  if (first) {
    const previousLabel = previousBalance
      ? formatBalance(previousBalance.amount, previousBalance.currency)
      : subscription.balance != null
        ? formatBalance(subscription.balance, currency)
        : null;
    const newAmount = parseFloat(first.available);
    const oldAmount = previousBalance
      ? previousBalance.amount
      : (subscription.balance ?? NaN);
    const showPrevious =
      previousLabel !== null &&
      Number.isFinite(oldAmount) &&
      Number.isFinite(newAmount) &&
      newAmount !== oldAmount;
    return {
      text: formatBalance(first.available, currency),
      previous: showPrevious ? previousLabel : null,
      amount: Number.isFinite(newAmount) ? newAmount : null,
      currency,
    };
  }

  return {
    text:
      subscription.balance != null
        ? formatBalance(subscription.balance, currency)
        : "-",
    previous: null,
    amount: subscription.balance ?? null,
    currency,
  };
}

const USAGE_LABELS: {
  key: "fiveHour" | "weekly" | "monthly";
  label: string;
}[] = [
  { key: "fiveHour", label: "5 小时" },
  { key: "weekly", label: "每周" },
  { key: "monthly", label: "每月" },
];

/**
 * QuotaProgress renders the one-time balance in the quota column. It uses the same usage-block /
 * usage-row / progress-bar structure so a one-time balance reads like any other
 *额度 window: a label, a "current / total" reading, the remaining percentage and
 * a depleting bar. The current value is the live queried available额度, or the
 * filled balance when nothing was queried; the total starts at the current
 * FIFO batch and includes all subsequent top-ups. A
 * current value above the total is clamped to 100% by getAmountPercent.
 * The whole row is hidden when the ratio cannot be computed — no total, or no
 * current amount — rather than showing a misleading 0%.
 */
export function oneTimeProgress(
  subscription: Subscription,
  balance: BalanceResult | null,
  fallbackCurrent: number | null
): { current: number | null; total: number | null } {
  const entries = (subscription.topUps ?? [])
    .filter((entry) => Number.isFinite(entry.amount) && entry.amount > 0)
    .sort((a, b) => a.occurredAt.localeCompare(b.occurredAt));
  if (entries.length === 0) return { current: null, total: null };

  const first = balance?.balanceInfos[0];
  const available = first ? Number(first.available) : fallbackCurrent;
  if (available == null || !Number.isFinite(available)) {
    return { current: null, total: null };
  }

  const granted = first?.granted == null ? 0 : Number(first.granted);
  const current = Math.max(
    0,
    available - (Number.isFinite(granted) ? granted : 0)
  );
  if (current === 0) {
    return { current, total: entries[entries.length - 1].amount };
  }

  let consumed =
    entries.reduce((sum, entry) => sum + entry.amount, 0) - current;
  let batchIndex = entries.length - 1;
  for (let index = 0; index < entries.length; index += 1) {
    if (consumed < entries[index].amount) {
      batchIndex = index;
      break;
    }
    consumed -= entries[index].amount;
  }

  const total = entries
    .slice(batchIndex)
    .reduce((sum, entry) => sum + entry.amount, 0);
  return { current, total };
}

export const QuotaProgress: Component<{
  current: number | null;
  total: number | null;
}> = (props) => {
  const percent = () => getAmountPercent(props.current, props.total);
  const tier = () => {
    const value = percent();
    // A one-time余额 is healthiest when full. Invert the consumption ratio so
    // low remaining (not high usage) drives the warning/danger tier.
    return value === null ? null : getProgressTier(100 - value);
  };
  const rounded = () => Math.round(percent() ?? 0);

  return (
    <Show when={tier()}>
      {(value) => (
        <div class="usage-block quota-block">
          <div class="usage-row">
            <span class="usage-label">额度余额</span>
            <span class="usage-percent">剩余 {percent()!.toFixed(1)}%</span>
          </div>
          <div
            class="usage-progress"
            role="progressbar"
            aria-label="额度余额"
            aria-valuemin="0"
            aria-valuemax="100"
            aria-valuenow={rounded()}
            aria-valuetext={`剩余 ${percent()!.toFixed(1)}%`}
          >
            <div
              class={`usage-progress-fill ${value()}`}
              style={{ width: `${rounded()}%` }}
            />
          </div>
          <span class="usage-amount">
            {props.current} / {props.total}
          </span>
        </div>
      )}
    </Show>
  );
};

/**
 * UsageWindowRow renders one usage bucket: the amounts, the rounded ratio and
 * the threshold-colored progress bar. The ratio helpers return null when the
 * limit is missing/zero/negative — the old stack hid the percent label and the
 * bar in that case instead of rendering a misleading "0%".
 */
const UsageWindowRow: Component<{ label: string; window: UsageWindow }> = (
  props
) => {
  const percent = () => getUsagePercent(props.window.used, props.window.limit);
  const tier = () => {
    const value = percent();
    return value === null ? null : getProgressTier(value);
  };
  const rounded = () => Math.round(percent() ?? 0);

  return (
    <div class="usage-block">
      <div class="usage-row">
        <span class="usage-label">{props.label}</span>
        <Show when={percent() !== null}>
          <span class="usage-percent">已用 {percent()!.toFixed(1)}%</span>
        </Show>
      </div>
      <Show when={tier()}>
        {(value) => (
          <div
            class="usage-progress"
            role="progressbar"
            aria-label={`${props.label}已用额度`}
            aria-valuemin="0"
            aria-valuemax="100"
            aria-valuenow={rounded()}
            aria-valuetext={`已用 ${percent()!.toFixed(1)}%`}
          >
            <div
              class={`usage-progress-fill ${value()}`}
              style={{ width: `${rounded()}%` }}
            />
          </div>
        )}
      </Show>
      <span class="usage-amount">
        {props.window.used} / {props.window.limit}
      </span>
    </div>
  );
};

/**
 * UsageWarnings renders the provider's free-form额度 metadata lines (plan
 * name, currency, cumulative spend, …). The field is declared in UsageResult
 * and produced by relay-style handlers, but was previously never displayed.
 */
export const UsageWarnings: Component<{ warnings?: string[] }> = (props) => (
  <Show when={props.warnings?.length}>
    <ul class="usage-warnings">
      <For each={props.warnings}>
        {(warning) => <li class="usage-warning">{warning}</li>}
      </For>
    </ul>
  </Show>
);

/**
 * UsageWindows renders the non-null usage buckets with their consumption
 * ratio and normal/warning/danger progress tier. Reset-time urgency coloring
 * belongs to the countdown ticket (#27/#40).
 */
export const UsageWindows: Component<{
  usage: {
    fiveHour: UsageWindow | null;
    weekly: UsageWindow | null;
    monthly: UsageWindow | null;
  };
}> = (props) => (
  <For each={USAGE_LABELS}>
    {(entry) => (
      <Show when={props.usage[entry.key]}>
        {(window) => <UsageWindowRow label={entry.label} window={window()} />}
      </Show>
    )}
  </For>
);
