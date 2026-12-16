import "@testing-library/jest-dom/vitest";
import { cleanup, fireEvent, render, within } from "@solidjs/testing-library";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { ResetSchedule } from "../subscriptions/types";
import { TimetableAxis } from "./TimetableAxis";

const NOW = new Date(2026, 11, 11, 10, 54).getTime();
const HOUR = 3_600_000;
const DAY = 24 * HOUR;
const later = (ms: number) => new Date(NOW + ms).toISOString();

function makeSchedule(overrides: Partial<ResetSchedule> = {}): ResetSchedule {
  return {
    id: "weekly",
    type: "weekly",
    enabled: true,
    exhausted: false,
    dayOfWeek: 2,
    nextResetTime: later(48 * HOUR),
    createdAt: later(-DAY),
    updatedAt: later(-DAY),
    ...overrides,
  };
}

beforeEach(() => {
  vi.useFakeTimers();
  vi.setSystemTime(NOW);
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

describe("TimetableAxis", () => {
  it("pairs each enabled reset with its own countdown, local time, and state", () => {
    const fiveHourTime = later(294 * 60_000);
    const view = render(() => (
      <TimetableAxis
        renewalDate="2027-06-15"
        resetSchedules={[
          makeSchedule(),
          makeSchedule({
            id: "five",
            type: "fiveHour",
            nextResetTime: fiveHourTime,
          }),
          makeSchedule({ id: "monthly", type: "monthly", enabled: false }),
        ]}
      />
    ));

    const [fiveHour, weekly, renewal] = view
      .getAllByRole("listitem")
      .map((row) => within(row));
    expect(view.getAllByRole("listitem")).toHaveLength(3);
    expect(fiveHour.getByText("5 小时重置")).toBeVisible();
    expect(fiveHour.getByText("还剩 4小时54分钟")).toBeVisible();
    expect(fiveHour.getByText("2026-12-11 15:48")).toHaveAttribute(
      "datetime",
      fiveHourTime
    );
    expect(fiveHour.getByText("可用")).toBeVisible();
    expect(fiveHour.getByText("最先发生")).toBeVisible();
    expect(weekly.getByText("每周二重置")).toBeVisible();
    expect(weekly.queryByText("最先发生")).toBeNull();
    expect(renewal.getByText("账单续费")).toBeVisible();
    expect(renewal.getByText("2027-06-15")).toHaveAttribute(
      "datetime",
      "2027-06-15"
    );
    expect(renewal.getByText("7 天以后")).toBeVisible();
    expect(view.container.querySelectorAll(".timetable-marker")).toHaveLength(
      2
    );
  });

  it("shows each cycle at its own scale, including monthly resets beyond seven days", () => {
    const view = render(() => (
      <TimetableAxis
        renewalDate={later(3 * DAY)}
        resetSchedules={[
          makeSchedule({
            id: "five",
            type: "fiveHour",
            nextResetTime: later(HOUR),
          }),
          makeSchedule({ nextResetTime: later(5 * DAY) }),
          makeSchedule({
            id: "monthly",
            type: "monthly",
            dayOfMonth: 10,
            nextResetTime: later(30 * DAY),
          }),
        ]}
      />
    ));
    const progress = [
      ...view.container.querySelectorAll<HTMLElement>(".timetable-track"),
    ].map((track) =>
      parseFloat(track.style.getPropertyValue("--timetable-position"))
    );
    expect(progress[0]).toBeCloseTo(80);
    expect(progress[1]).toBeCloseTo((2 / 7) * 100);
    expect(progress[2]).toBeCloseTo(100 / 31);
    expect(progress[3]).toBeCloseTo((3 / 7) * 100);
    expect(view.getByText("月度周期 · 已过 3%")).toBeVisible();
    expect(view.getByText("未来 7 天")).toBeVisible();
    expect(
      view.container.querySelectorAll(".timetable-cycle-end")
    ).toHaveLength(3);
  });

  it("does not mark malformed or passed reset times as upcoming", () => {
    const view = render(() => (
      <TimetableAxis
        renewalDate="2026-12-11"
        resetSchedules={[
          makeSchedule({ nextResetTime: later(-HOUR) }),
          makeSchedule({
            id: "monthly",
            type: "monthly",
            nextResetTime: "invalid date",
          }),
        ]}
      />
    ));
    expect(view.getByText("今天续费")).toBeVisible();
    expect(view.getByText("重置时间已过")).toBeVisible();
    expect(view.getByText("暂无重置时间")).toBeVisible();
    expect(view.queryByText("最先发生")).toBeNull();
    expect(view.container.querySelectorAll(".timetable-marker")).toHaveLength(
      0
    );
  });

  it("fills each cycle with its matching current usage while the clock tracks elapsed time", () => {
    const view = render(() => (
      <TimetableAxis
        resetSchedules={[
          makeSchedule({
            id: "five",
            type: "fiveHour",
            nextResetTime: later(HOUR),
          }),
          makeSchedule(),
          makeSchedule({
            id: "monthly",
            type: "monthly",
            nextResetTime: later(15 * DAY),
          }),
        ]}
        usage={{
          provider: "example",
          fiveHour: {
            used: "0",
            limit: "100",
            remaining: "100",
            resetTime: null,
          },
          weekly: {
            used: "94",
            limit: "100",
            remaining: "6",
            resetTime: later(48 * HOUR),
          },
          monthly: {
            used: "56",
            limit: "100",
            remaining: "44",
            resetTime: later(-HOUR),
          },
        }}
        usageRequestedAt={NOW - HOUR}
      />
    ));
    const [fiveHour, weekly, monthly] = view.getAllByRole("listitem");
    expect(within(fiveHour).getByText("额度已用 0.0%")).toBeVisible();
    const fiveHourTrack =
      fiveHour.querySelector<HTMLElement>(".timetable-track")!;
    expect(fiveHourTrack.style.getPropertyValue("--timetable-position")).toBe(
      "0%"
    );
    expect(
      parseFloat(fiveHourTrack.style.getPropertyValue("--timetable-elapsed"))
    ).toBeCloseTo(80);
    expect(
      fiveHourTrack.querySelector(".timetable-now .timetable-clock")
    ).not.toBeNull();
    expect(within(weekly).getByText("额度已用 94.0%")).toBeVisible();
    expect(
      within(monthly).getByText("上周期用量已过期，待重新查询")
    ).toBeVisible();
    expect(within(monthly).queryByText(/额度已用/)).toBeNull();
  });

  it("preserves the weekly/monthly urgency ramp without coloring five-hour or distant resets", () => {
    const view = render(() => (
      <TimetableAxis
        resetSchedules={[
          makeSchedule(),
          makeSchedule({
            id: "monthly",
            type: "monthly",
            nextResetTime: later(180 * HOUR),
          }),
          makeSchedule({
            id: "five",
            type: "fiveHour",
            nextResetTime: later(HOUR),
          }),
          makeSchedule({ id: "far", nextResetTime: later(120 * HOUR) }),
        ]}
      />
    ));
    const countdowns = view.container.querySelectorAll<HTMLElement>(
      ".timetable-countdown"
    );
    const lightColors = [...countdowns].map((el) =>
      el.style.getPropertyValue("--timetable-countdown-light")
    );
    expect(lightColors).toEqual([
      "",
      "hsl(23, 76.7%, 31%)",
      "",
      "hsl(23, 76.7%, 31%)",
    ]);
  });

  it("toggles exhaustion through the matching row's status button", () => {
    const onToggle = vi.fn();
    const view = render(() => (
      <TimetableAxis
        resetSchedules={[makeSchedule({ exhausted: true })]}
        onToggle={onToggle}
      />
    ));
    fireEvent.click(
      view.getByRole("button", { name: "每周二重置：已用尽，标为可用" })
    );
    expect(onToggle).toHaveBeenCalledWith("weekly", false);
  });

  it("updates the countdown and next marker as time passes", () => {
    const view = render(() => (
      <TimetableAxis
        resetSchedules={[
          makeSchedule({
            id: "five",
            type: "fiveHour",
            nextResetTime: later(30_000),
          }),
          makeSchedule({ nextResetTime: later(61 * 60_000) }),
        ]}
      />
    ));
    const [fiveHour, weekly] = view
      .getAllByRole("listitem")
      .map((row) => within(row));
    expect(fiveHour.getByText("不到 1 分钟")).toBeVisible();
    expect(fiveHour.getByText("最先发生")).toBeVisible();
    expect(weekly.getByText("还剩 1小时1分钟")).toBeVisible();

    vi.advanceTimersByTime(60_000);

    expect(fiveHour.getByText("重置时间已过")).toBeVisible();
    expect(fiveHour.queryByText("最先发生")).toBeNull();
    expect(weekly.getByText("还剩 1小时")).toBeVisible();
    expect(weekly.getByText("最先发生")).toBeVisible();
  });
});
