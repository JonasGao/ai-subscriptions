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
    expect(renewal.getByText("30 天以后")).toBeVisible();
    expect(view.container.querySelectorAll(".timetable-marker")).toHaveLength(
      2
    );
  });

  it("plots the deadline, not an elapsed-cycle percentage, on the 30-day scale", () => {
    const view = render(() => (
      <TimetableAxis
        resetSchedules={[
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
    const ticks =
      view.container.querySelectorAll<HTMLElement>(".timetable-tick");
    expect(ticks).toHaveLength(7);
    expect(ticks[0]).toHaveTextContent("现在");
    expect(ticks[1]).toHaveTextContent("12-16");
    expect(ticks[6]).toHaveTextContent("01-10");
    expect(ticks[0].style.left).toBe("0%");
    expect(ticks[6].style.left).toBe("100%");
    const markers =
      view.container.querySelectorAll<HTMLElement>(".timetable-marker");
    expect(markers).toHaveLength(2);
    expect(parseFloat(markers[0].style.left)).toBeCloseTo(100 / 6);
    expect(markers[1].style.left).toBe("100%");
    expect(view.queryByText("30 天以后")).toBeNull();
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
