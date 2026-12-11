import { createMemo, For, Show, type Component } from "solid-js";
import { createNow } from "../lib/useNow";
import type { ResetSchedule } from "../subscriptions/types";
import {
  formatRemainingDuration,
  getResetUrgencyColor,
  sortResetSchedules,
  urgencyColorForTheme,
} from "../subscriptions/reset";

const DAY_MS = 86_400_000;
const AXIS_MS = 30 * DAY_MS;
const TICKS = [0, 1, 2, 3, 4, 5, 6];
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

const tickPosition = (tick: number) => `${(tick / 6) * 100}%`;

interface EntryProps {
  label: string;
  moment?: Moment;
  schedule?: ResetSchedule;
  onToggle?: ScheduleToggle;
  now: number;
  next: number;
}

const TimetableEntry: Component<EntryProps> = (props) => {
  const remaining = () => (props.moment?.date.getTime() ?? NaN) - props.now;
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
      <div class="timetable-lane">
        <Show
          when={remaining() > 0 && remaining() <= AXIS_MS}
          fallback={
            <Show when={remaining() > AXIS_MS}>
              <span class="timetable-range-note">30 天以后</span>
            </Show>
          }
        >
          <div class="timetable-ruler" aria-hidden="true">
            <For each={TICKS}>
              {(tick) => (
                <span
                  class="timetable-graduation"
                  style={{ left: tickPosition(tick) }}
                />
              )}
            </For>
            <span
              class="timetable-marker"
              style={{ left: `${(remaining() / AXIS_MS) * 100}%` }}
            />
          </div>
        </Show>
      </div>
    </li>
  );
};

interface TimetableAxisProps {
  renewalDate?: string;
  resetSchedules?: ResetSchedule[];
  onToggle?: ScheduleToggle;
}

/** One date scale shared by all configured renewal/reset events. */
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
        <div class="timetable-lane">
          <span>未来 30 天</span>
          <div class="timetable-ticks">
            <For each={TICKS}>
              {(tick) => (
                <span
                  class="timetable-tick"
                  style={{ left: tickPosition(tick) }}
                >
                  {tick === 0
                    ? "现在"
                    : monthDay(new Date(now() + tick * 5 * DAY_MS))}
                </span>
              )}
            </For>
          </div>
        </div>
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
    </div>
  );
};
