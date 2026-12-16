import { createMemo, For, Show, type Component } from "solid-js";
import { createNow } from "../lib/useNow";
import type {
  ResetSchedule,
  UsageResult,
  UsageWindow,
} from "../subscriptions/types";
import { getProgressTier, getUsagePercent } from "../subscriptions/usage";
import {
  formatRemainingDuration,
  getResetUrgencyColor,
  resetCycleStart,
  sortResetSchedules,
  urgencyColorForTheme,
} from "../subscriptions/reset";

const DAY_MS = 86_400_000;
const WEEK_MS = 7 * DAY_MS;
const CYCLE_LABELS = {
  fiveHour: "5 小时周期",
  weekly: "7 天周期",
  monthly: "月度周期",
};
const WEEKDAYS = ["日", "一", "二", "三", "四", "五", "六"];

type ScheduleToggle = (scheduleId: string, exhausted: boolean) => void;

interface Moment {
  date: Date;
  dateOnly: boolean;
  value: string;
}

const twoDigits = (value: number) => String(value).padStart(2, "0");
const monthDay = (date: Date) =>
  `${twoDigits(date.getMonth() + 1)}-${twoDigits(date.getDate())}`;
const calendarDate = (date: Date) => `${date.getFullYear()}-${monthDay(date)}`;

function readMoment(value: string | undefined): Moment | undefined {
  if (!value) return undefined;
  // A renewal date from the date input is a calendar day, not UTC midnight.
  const dateOnly = /^\d{4}-\d{2}-\d{2}$/.test(value);
  const date = new Date(dateOnly ? `${value}T00:00:00` : value);
  if (!Number.isFinite(+date) || (dateOnly && calendarDate(date) !== value)) {
    return undefined;
  }
  return { date, dateOnly, value };
}

function scheduleLabel(schedule: ResetSchedule): string {
  switch (schedule.type) {
    case "fiveHour":
      return "5 小时重置";
    case "weekly": {
      const day = WEEKDAYS[schedule.dayOfWeek ?? -1];
      return day ? `每周${day}重置` : "每周重置";
    }
    case "monthly":
      return schedule.dayOfMonth
        ? `每月 ${schedule.dayOfMonth} 日重置`
        : "每月重置";
  }
}

function countdown(
  moment: Moment | undefined,
  now: number,
  isReset: boolean
): string {
  if (!moment) return isReset ? "暂无重置时间" : "暂无续费日期";
  if (moment.dateOnly) {
    // Round the difference between local midnights to allow for DST.
    const today = new Date(now);
    today.setHours(0, 0, 0, 0);
    const days = Math.round((+moment.date - +today) / DAY_MS);
    if (days === 0) return isReset ? "今天重置" : "今天续费";
    if (days > 0) return `还剩 ${days} 天`;
  }
  const remaining = +moment.date - now;
  if (remaining <= 0) return isReset ? "重置时间已过" : "续费日期已过";
  if (remaining < 60_000) return "不到 1 分钟";
  return `还剩 ${formatRemainingDuration(remaining)}`;
}

interface EntryProps {
  label: string;
  moment?: Moment;
  schedule?: ResetSchedule;
  usageWindow?: UsageWindow | null;
  usageRequestedAt?: number | null;
  onToggle?: ScheduleToggle;
  now: number;
  next: number;
}

const TimetableEntry: Component<EntryProps> = (props) => {
  const remaining = () => (props.moment?.date.getTime() ?? NaN) - props.now;
  const cycleProgress = createMemo(() => {
    const { schedule, moment, now } = props;
    if (!schedule || !moment || !(remaining() > 0)) return;
    const start = resetCycleStart(schedule, moment.date);
    const percent = Math.max(0, (now - start) / (+moment.date - start)) * 100;
    return { label: CYCLE_LABELS[schedule.type], percent, start };
  });
  const usageProgress = createMemo(() => {
    const { usageWindow, usageRequestedAt, now } = props;
    const cycle = cycleProgress();
    if (!usageWindow || !cycle) return;
    const providerReset = Date.parse(usageWindow.resetTime ?? "");
    const stale = Number.isFinite(providerReset)
      ? providerReset <= now || providerReset <= cycle.start
      : usageRequestedAt != null && usageRequestedAt < cycle.start;
    const percent = stale
      ? null
      : getUsagePercent(usageWindow.used, usageWindow.limit);
    return {
      percent,
      stale,
      tier: percent === null ? undefined : getProgressTier(percent),
    };
  });
  const isNext = () => props.moment?.date.getTime() === props.next;
  const urgency = () => {
    const schedule = props.schedule;
    if (!schedule || schedule.type === "fiveHour" || !(remaining() > 0)) return;
    return (
      getResetUrgencyColor(schedule.type, schedule.nextResetTime, props.now) ??
      undefined
    );
  };
  const quotaStatus = () => (props.schedule?.exhausted ? "已用尽" : "可用");
  const toggleLabel = () =>
    props.schedule?.exhausted ? "标为可用" : "标为已用尽";

  return (
    <li
      class="timetable-entry timetable-line"
      classList={{ "timetable-next": isNext() }}
    >
      <div class="timetable-event">
        <span>{props.label}</span>
        <Show when={isNext()}>
          <span class="timetable-next-label">最先发生</span>
        </Show>
      </div>
      <div class="timetable-readout">
        <span
          class="timetable-countdown"
          style={{
            "--timetable-countdown-light": urgency(),
            "--timetable-countdown-dark": urgencyColorForTheme(urgency(), true),
          }}
        >
          {countdown(props.moment, props.now, !!props.schedule)}
        </span>
        <Show when={props.moment}>
          {(moment) => (
            <time class="timetable-date" dateTime={moment().value}>
              {calendarDate(moment().date)}
              {moment().dateOnly
                ? ""
                : ` ${twoDigits(moment().date.getHours())}:${twoDigits(moment().date.getMinutes())}`}
            </time>
          )}
        </Show>
      </div>
      <div class="timetable-state">
        <Show
          when={props.schedule}
          fallback={<span aria-hidden="true">—</span>}
        >
          {(schedule) => (
            <Show when={props.onToggle} fallback={quotaStatus()}>
              <button
                type="button"
                class="timetable-toggle"
                classList={{ "timetable-exhausted": schedule().exhausted }}
                aria-label={`${props.label}：${quotaStatus()}，${toggleLabel()}`}
                title={toggleLabel()}
                onClick={() =>
                  props.onToggle?.(schedule().id, !schedule().exhausted)
                }
              >
                {quotaStatus()}
              </button>
            </Show>
          )}
        </Show>
      </div>
      <div class="timetable-lane" data-usage-tier={usageProgress()?.tier}>
        <Show when={cycleProgress()}>
          {(progress) => (
            <>
              <div class="timetable-scale">
                <span>
                  {progress().label} · 已过 {Math.floor(progress().percent)}%
                </span>
                <Show when={usageProgress()?.percent != null}>
                  <span class="timetable-used">
                    额度已用 {usageProgress()?.percent?.toFixed(1)}%
                  </span>
                </Show>
              </div>
              <div
                class="timetable-track timetable-cycle-track"
                aria-hidden="true"
                style={{
                  "--timetable-position": `${usageProgress()?.percent ?? progress().percent}%`,
                  "--timetable-elapsed": `${progress().percent}%`,
                }}
              >
                <span class="timetable-fill" />
                <span class="timetable-now">
                  <svg
                    class="timetable-clock"
                    viewBox="0 0 18 18"
                    fill="none"
                    stroke="currentColor"
                    stroke-width="1.5"
                    stroke-linecap="round"
                  >
                    <circle cx="9" cy="9" r="7.5" />
                    <path d="M9 5v4h3.5" />
                  </svg>
                </span>
                <span class="timetable-marker timetable-cycle-end" />
              </div>
              <div class="timetable-scale">
                <span>周期开始</span>
                <span>重置</span>
              </div>
              <Show when={usageProgress()?.percent == null}>
                <div class="timetable-range-note">
                  {usageProgress()?.stale
                    ? "上周期用量已过期，待重新查询"
                    : "暂无本周期用量"}
                </div>
              </Show>
            </>
          )}
        </Show>
        <Show when={!props.schedule && remaining() > 0}>
          <Show
            when={remaining() <= WEEK_MS}
            fallback={<span class="timetable-range-note">7 天以后</span>}
          >
            <div class="timetable-scale">
              <span>现在</span>
              <span>未来 7 天</span>
            </div>
            <div
              class="timetable-track"
              aria-hidden="true"
              style={{
                "--timetable-position": `${(remaining() / WEEK_MS) * 100}%`,
              }}
            >
              <span class="timetable-fill" />
              <span class="timetable-marker" />
            </div>
          </Show>
        </Show>
      </div>
    </li>
  );
};

interface TimetableAxisProps {
  renewalDate?: string;
  resetSchedules?: ResetSchedule[];
  usage?: UsageResult | null;
  usageRequestedAt?: number | null;
  onToggle?: ScheduleToggle;
}

/** One row per event, with a time scale for each reset cycle. */
export const TimetableAxis: Component<TimetableAxisProps> = (props) => {
  const now = createNow();
  const schedules = createMemo(() =>
    sortResetSchedules(props.resetSchedules ?? []).filter(
      (schedule) => schedule.enabled
    )
  );
  const renewal = createMemo(() => readMoment(props.renewalDate));
  const next = createMemo(() => {
    const dates = [
      renewal(),
      ...schedules().map((schedule) => readMoment(schedule.nextResetTime)),
    ];
    const current = now();
    return Math.min(
      ...dates.flatMap((event) =>
        event && +event.date > current ? [+event.date] : []
      )
    );
  });

  return (
    <div class="timetable-axis">
      <div class="timetable-head timetable-line" aria-hidden="true">
        <span class="timetable-event">事项</span>
        <span class="timetable-readout">下次时间（本地）</span>
        <span class="timetable-state">额度状态</span>
        <span class="timetable-lane">周期进度与用量</span>
      </div>
      <ul class="timetable-list" role="list" aria-label="续费与重置时刻表">
        <For each={schedules()}>
          {(schedule) => {
            const moment = createMemo(() => readMoment(schedule.nextResetTime));
            return (
              <TimetableEntry
                label={scheduleLabel(schedule)}
                moment={moment()}
                schedule={schedule}
                usageWindow={props.usage?.[schedule.type]}
                usageRequestedAt={props.usageRequestedAt}
                onToggle={props.onToggle}
                now={now()}
                next={next()}
              />
            );
          }}
        </For>
        <Show when={props.renewalDate}>
          <TimetableEntry
            label="账单续费"
            moment={renewal()}
            now={now()}
            next={next()}
          />
        </Show>
      </ul>
      <Show
        when={schedules().some(
          (schedule) => Date.parse(schedule.nextResetTime) > now()
        )}
      >
        <p class="timetable-legend">
          时钟下的方块表示现在，右端圆点表示重置。有用量时，进度条填色表示额度已用。
        </p>
      </Show>
    </div>
  );
};
