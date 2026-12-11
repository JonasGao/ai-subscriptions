import { cleanup, render, screen } from "@solidjs/testing-library";
import { afterEach, describe, expect, it } from "vitest";
import { TimetableHeader } from "./TimetableHeader";

describe("TimetableHeader", () => {
  afterEach(cleanup);

  it("renders the seven columns as a table row", () => {
    render(() => <TimetableHeader />);

    for (const name of ["序号", "服务", "金额", "账单周期", "状态", "操作"]) {
      expect(screen.getByText(name)).toBeTruthy();
    }
    expect(screen.getByText("额度")).toBeTruthy();
    expect(
      document.querySelector(".timetable-header")!.getAttribute("role")
    ).toBe("row");
    expect(document.querySelectorAll('[role="columnheader"]').length).toBe(7);
  });
});
