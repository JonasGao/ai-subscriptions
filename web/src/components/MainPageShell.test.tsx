// Parity port of __tests__/MainPageShell.test.tsx (1 case, docs/parity-matrix.md).

import { cleanup, fireEvent, render, screen } from "@solidjs/testing-library";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { MainPageShell } from "./MainPageShell";

vi.mock("./ThemeToggle", () => ({
  ThemeToggle: () => null,
}));

describe("MainPageShell", () => {
  beforeEach(() => {
    vi.stubGlobal("matchMedia", vi.fn().mockReturnValue({ matches: false }));
  });

  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  it("links every main page to its own path and marks the active page", () => {
    render(() => (
      <MainPageShell activePage="tools">
        <p>页面内容</p>
      </MainPageShell>
    ));

    expect(
      screen.getByRole("link", { name: "订阅" }).getAttribute("href")
    ).toBe("/subscriptions");
    expect(
      screen.getByRole("link", { name: "工具" }).getAttribute("href")
    ).toBe("/tools");
    expect(
      screen.getByRole("link", { name: "代理订阅" }).getAttribute("href")
    ).toBe("/proxy-subscriptions");
    expect(
      screen.getByRole("link", { name: "通知" }).getAttribute("href")
    ).toBe("/notifications");
    expect(
      screen.getByRole("link", { name: "工具" }).getAttribute("aria-current")
    ).toBe("page");
    expect(
      screen.getByRole("link", { name: "订阅" }).hasAttribute("aria-current")
    ).toBe(false);
    expect(screen.getByText("页面内容")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "更多设置" })).toBeNull();
  });

  it("opens the phone settings menu and restores focus on Escape", () => {
    vi.stubGlobal("matchMedia", vi.fn().mockReturnValue({ matches: true }));
    render(() => (
      <MainPageShell activePage="providers">
        <p>页面内容</p>
      </MainPageShell>
    ));

    const trigger = screen.getByRole("button", { name: "更多设置" });
    expect(trigger.getAttribute("aria-expanded")).toBe("false");
    fireEvent.click(trigger);
    expect(trigger.getAttribute("aria-expanded")).toBe("true");
    expect(screen.getByRole("link", { name: "提供商管理" })).toBeTruthy();
    expect(screen.getByRole("link", { name: "修改密码" })).toBeTruthy();
    expect(document.activeElement).toBe(
      screen.getByRole("link", { name: "提供商管理" })
    );

    fireEvent.keyDown(document, { key: "Escape" });
    expect(trigger.getAttribute("aria-expanded")).toBe("false");
    expect(document.activeElement).toBe(trigger);
  });

  it("closes the phone settings menu when a pointer lands outside", () => {
    vi.stubGlobal("matchMedia", vi.fn().mockReturnValue({ matches: true }));
    render(() => (
      <MainPageShell activePage="tools">
        <button type="button">页面操作</button>
      </MainPageShell>
    ));

    const trigger = screen.getByRole("button", { name: "更多设置" });
    fireEvent.click(trigger);
    fireEvent.pointerDown(screen.getByRole("button", { name: "页面操作" }));
    expect(trigger.getAttribute("aria-expanded")).toBe("false");
  });
});
