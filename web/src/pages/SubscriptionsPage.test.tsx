// Page-level flow for ticket #26: the list renders real API data, and
// create → pause → delete round-trips through the subscription routes.

import {
  cleanup,
  fireEvent,
  screen,
  waitFor,
  within,
} from "@solidjs/testing-library";
import { afterEach, describe, expect, it, vi } from "vitest";
import { renderAt, stubFetch } from "../test-utils";
import type { Subscription } from "../subscriptions/types";
const activeSession = {
  body: {
    user: {
      id: "1",
      username: "admin",
      name: "admin",
      email: "admin@local",
      isInitial: false,
    },
  },
};

const tagStable = {
  id: "tag-1",
  name: "稳定",
  createdAt: "2026-01-01T00:00:00.000Z",
  updatedAt: "2026-01-01T00:00:00.000Z",
};

function subscription(overrides: Partial<Subscription> = {}): Subscription {
  return {
    id: "sub-1",
    name: "Kimi Code",
    category: "官方订阅",
    provider: "moonshot",
    subscriptionType: "recurring",
    billingCycle: "monthly",
    price: 20,
    status: "active",
    planId: "kimi-code",
    tagIds: ["tag-1"],
    createdAt: "2026-01-01T00:00:00.000Z",
    updatedAt: "2026-01-01T00:00:00.000Z",
    ...overrides,
  };
}

function baseStubs(subs: Subscription[]) {
  return {
    "GET /api/auth/session": activeSession,
    "GET /api/subscriptions": { body: subs },
    "GET /api/categories": { body: ["官方订阅", "中转站"] },
    "GET /api/tags": { body: [tagStable] },
    "GET /api/providers": {
      body: [
        {
          id: "moonshot",
          name: "月之暗面",
          subscriptionTypes: ["recurring", "one-time"],
          capabilities: {
            usage: { supported: true, adapter: "moonshot:kimi-code" },
            balance: { supported: true, adapter: "moonshot" },
            models: { supported: true, adapter: "openai-compatible" },
          },
          supportsUsageQuery: true,
          supportsBalanceQuery: true,
          supportsModelsQuery: true,
          plans: [{ id: "kimi-code", name: "Kimi Code" }],
        },
      ],
    },
  };
}

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.unstubAllEnvs();
});

describe("订阅列表页", () => {
  it("folds details by default and applies bulk toggles to the filtered rows", async () => {
    stubFetch(
      baseStubs([
        subscription({
          renewalDate: "2027-01-01T00:00:00Z",
          notes: "周期订阅备注",
        }),
        subscription({
          id: "prepaid",
          name: "Prepaid",
          subscriptionType: "one-time",
          notes: "一次性订阅备注",
        }),
        subscription({ id: "no-details", name: "No details" }),
      ])
    );
    renderAt("/subscriptions");

    const heading = await screen.findByRole("heading", { name: "Kimi Code" });
    const kimi = within(heading.closest("article")!);
    const disclosure = kimi.getByRole("button", { name: "展开详情" });
    const panel = document.getElementById(
      disclosure.getAttribute("aria-controls")!
    )!;
    expect(disclosure).toHaveAttribute("aria-expanded", "false");
    expect(panel).toHaveAttribute("hidden");
    expect(kimi.queryByRole("list", { name: "续费与重置时刻表" })).toBeNull();
    expect(screen.getAllByRole("button", { name: "展开详情" })).toHaveLength(2);

    fireEvent.click(disclosure);
    expect(kimi.getByRole("list", { name: "续费与重置时刻表" })).toBeVisible();
    expect(kimi.getByText("账单续费")).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "展开全部详情" }));
    expect(screen.getAllByRole("button", { name: "收起详情" })).toHaveLength(2);

    const search = screen.getByRole("searchbox", { name: "搜索订阅" });
    fireEvent.input(search, { target: { value: "Kimi" } });
    fireEvent.click(screen.getByRole("button", { name: "收起全部详情" }));
    expect(screen.queryByRole("list", { name: "续费与重置时刻表" })).toBeNull();

    fireEvent.input(search, { target: { value: "" } });
    expect(screen.getAllByRole("button", { name: "收起详情" })).toHaveLength(1);
    const prepaid = screen
      .getByRole("heading", { name: "Prepaid" })
      .closest("article")!;
    expect(within(prepaid).getByText("一次性订阅备注")).toBeVisible();
  });

  it("saves the balance directly on a one-time subscription without a balance endpoint", async () => {
    const original = subscription({
      id: "prepaid",
      name: "Prepaid",
      subscriptionType: "one-time",
      price: 200,
      balance: 68.5,
      balanceCurrency: "CNY",
      topUps: [
        { id: "first", amount: 200, occurredAt: "2026-01-01T00:00:00.000Z" },
      ],
    });
    const save = vi.fn(() => ({ body: { ...original, balance: 50.25 } }));
    const fetchMock = stubFetch({
      ...baseStubs([subscription(), original]),
      "PUT /api/subscriptions/prepaid": save,
    });
    renderAt("/subscriptions");

    const trigger = await screen.findByRole("button", {
      name: "修改余额（¥68.50）",
    });
    const recurring = screen
      .getByRole("heading", { name: "Kimi Code" })
      .closest("article")!;
    expect(
      within(recurring).queryByRole("button", { name: /余额/ })
    ).toBeNull();
    fireEvent.click(trigger);
    const dialog = within(screen.getByRole("dialog", { name: "修改余额" }));
    const input = dialog.getByRole<HTMLInputElement>("textbox", {
      name: "当前余额 (¥)",
    });
    await waitFor(() => expect(input).toHaveFocus());
    expect(input).toHaveValue("68.5");
    expect([input.selectionStart, input.selectionEnd]).toEqual([0, 4]);
    fireEvent.input(input, { target: { value: "50.25" } });
    fireEvent.submit(input.form!);

    await waitFor(() => {
      expect(trigger).toHaveAccessibleName("修改余额（¥50.25）");
      expect(trigger).toHaveFocus();
    });
    expect(screen.queryByRole("dialog", { name: "修改余额" })).toBeNull();
    expect(screen.getByText("50.25 / 200")).toBeVisible();
    expect(save).toHaveBeenCalledTimes(1);
    expect(fetchMock).toHaveBeenCalledWith(
      "/api/subscriptions/prepaid",
      expect.objectContaining({ method: "PUT", body: '{"balance":50.25}' })
    );
    expect(
      fetchMock.mock.calls.some(([url]) => String(url).endsWith("/balance"))
    ).toBe(false);
  });

  it("keeps the edited amount on failure and can retry a zero balance after a query", async () => {
    const original = subscription({
      id: "prepaid",
      name: "Prepaid",
      subscriptionType: "one-time",
      hasCredentials: true,
      balanceCurrency: "USD",
      price: 200,
      topUps: [
        { id: "first", amount: 200, occurredAt: "2026-01-01T00:00:00.000Z" },
      ],
    });
    const save = vi
      .fn()
      .mockReturnValueOnce({ status: 500, body: { error: "暂时无法保存" } })
      .mockReturnValueOnce({ body: { ...original, balance: 0 } });
    stubFetch({
      ...baseStubs([original]),
      "GET /api/providers": {
        body: [
          {
            id: "moonshot",
            subscriptionTypes: ["recurring", "one-time"],
            balanceApiUrl: "https://example.com/balance",
            capabilities: {
              usage: { supported: true, adapter: "moonshot:kimi-code" },
              balance: { supported: true, adapter: "moonshot" },
              models: { supported: true, adapter: "openai-compatible" },
            },
            supportsUsageQuery: true,
            supportsBalanceQuery: true,
            supportsModelsQuery: true,
          },
        ],
      },
      "GET /api/subscriptions/prepaid/balance": {
        body: {
          provider: "moonshot",
          isAvailable: true,
          balanceInfos: [
            {
              currency: "USD",
              available: "80",
              total: null,
              toppedUp: "70",
              granted: "10",
              used: null,
              frozen: null,
            },
          ],
        },
      },
      "PUT /api/subscriptions/prepaid": save,
    });
    renderAt("/subscriptions");

    const trigger = await screen.findByRole("button", {
      name: "修改余额（$80.00）",
    });
    expect(screen.getByText("70 / 200")).toBeVisible();
    fireEvent.click(trigger);
    const dialog = within(screen.getByRole("dialog", { name: "修改余额" }));
    const input = dialog.getByRole<HTMLInputElement>("textbox", {
      name: "当前余额 ($)",
    });
    fireEvent.input(input, { target: { value: "-1" } });
    fireEvent.submit(input.form!);
    expect(dialog.getByRole("alert")).toHaveTextContent("请输入有效的非负余额");
    expect(save).not.toHaveBeenCalled();

    fireEvent.input(input, { target: { value: "0" } });
    fireEvent.submit(input.form!);
    expect(await dialog.findByRole("alert")).toHaveTextContent("暂时无法保存");
    expect(input).toHaveValue("0");
    expect(trigger).toHaveTextContent("$80.00");
    fireEvent.submit(input.form!);

    expect(
      await screen.findByRole("button", { name: "修改余额（$0.00）" })
    ).toBeVisible();
    expect(screen.getByText("0 / 200")).toBeVisible();
    expect(screen.queryByText("70 / 200")).toBeNull();
    expect(save).toHaveBeenCalledTimes(2);
  });

  it("updates a queried balance and its progress after appending a top-up", async () => {
    const original = subscription({
      id: "prepaid",
      name: "Prepaid",
      subscriptionType: "one-time",
      billingCycle: undefined,
      price: 300,
      balance: 100,
      hasCredentials: true,
      topUps: [
        { id: "first", amount: 100, occurredAt: "2026-01-01T00:00:00.000Z" },
        { id: "second", amount: 100, occurredAt: "2026-02-01T00:00:00.000Z" },
        { id: "third", amount: 100, occurredAt: "2026-03-01T00:00:00.000Z" },
      ],
    });
    const appended = {
      ...original,
      price: 325,
      balance: 205,
      topUps: [
        ...original.topUps!,
        { id: "fourth", amount: 25, occurredAt: "2026-04-01T00:00:00.000Z" },
      ],
    };
    stubFetch({
      ...baseStubs([original]),
      "GET /api/providers": {
        body: [
          {
            id: "moonshot",
            name: "月之暗面",
            balanceApiUrl: "https://api.moonshot.cn/v1/users/me/balance",
            subscriptionTypes: ["recurring", "one-time"],
            capabilities: {
              usage: { supported: true, adapter: "moonshot:kimi-code" },
              balance: { supported: true, adapter: "moonshot" },
              models: { supported: true, adapter: "openai-compatible" },
            },
            supportsUsageQuery: true,
            supportsBalanceQuery: true,
            supportsModelsQuery: true,
            plans: [{ id: "kimi-code", name: "Kimi Code" }],
          },
        ],
      },
      "GET /api/subscriptions/prepaid/balance": {
        body: {
          provider: "moonshot",
          isAvailable: true,
          balanceInfos: [
            {
              currency: "CNY",
              available: "180",
              total: null,
              toppedUp: "150",
              granted: "30",
              used: null,
              frozen: null,
            },
          ],
        },
      },
      "POST /api/subscriptions/prepaid/top-ups": {
        status: 201,
        body: appended,
      },
    });

    renderAt("/subscriptions");

    expect(await screen.findByText("150 / 200")).toBeTruthy();
    expect(
      screen.getByText("¥180.00", { selector: ".balance-amount" })
    ).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "更多" }));
    fireEvent.click(screen.getByRole("button", { name: "追加充值" }));
    fireEvent.input(screen.getByLabelText("充值金额 (¥)"), {
      target: { value: "25" },
    });
    fireEvent.submit(
      screen.getByRole("button", { name: "保存" }).closest("form")!
    );

    expect(await screen.findByText("175 / 225")).toBeTruthy();
    expect(screen.getAllByText("¥325.00")).toHaveLength(2);
    expect(screen.getAllByText("¥205.00")).toHaveLength(2);
  });

  it("appends, edits and deletes top-ups from the one-time subscription card", async () => {
    const original = subscription({
      id: "prepaid",
      name: "Prepaid",
      subscriptionType: "one-time",
      price: 10,
      balance: 4,
      topUps: [
        { id: "first", amount: 10, occurredAt: "2026-01-01T00:00:00.000Z" },
      ],
    });
    const appended = {
      ...original,
      price: 15,
      balance: 9,
      topUps: [
        ...original.topUps!,
        { id: "second", amount: 5, occurredAt: "2026-02-01T00:00:00.000Z" },
      ],
    };
    const edited = {
      ...appended,
      price: 17,
      topUps: [
        ...original.topUps!,
        { id: "second", amount: 7, occurredAt: "2026-02-01T00:00:00.000Z" },
      ],
    };
    const deleted = { ...edited, price: 10, topUps: original.topUps };
    const fetchMock = stubFetch({
      ...baseStubs([original]),
      "POST /api/subscriptions/prepaid/top-ups": {
        status: 201,
        body: appended,
      },
      "PUT /api/subscriptions/prepaid/top-ups/second": { body: edited },
      "DELETE /api/subscriptions/prepaid/top-ups/second": { body: deleted },
    });
    renderAt("/subscriptions");
    await screen.findByRole("heading", { name: "Prepaid" });
    fireEvent.click(screen.getByRole("button", { name: "更多" }));
    fireEvent.click(screen.getByRole("button", { name: "追加充值" }));
    fireEvent.input(screen.getByLabelText("充值金额 (¥)"), {
      target: { value: "5" },
    });
    fireEvent.submit(
      screen.getByRole("button", { name: "保存" }).closest("form")!
    );
    const saveStatus = await screen.findByRole("status");
    expect(saveStatus).toHaveTextContent("充值记录已保存");
    expect(saveStatus.closest(".cell-quota")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "展开详情" }));
    expect(screen.getAllByText("¥15.00").length).toBeGreaterThan(0);
    expect(
      fetchMock.mock.calls.some(
        ([url, init]) =>
          String(url).endsWith("/top-ups") && init?.method === "POST"
      )
    ).toBe(true);

    const secondRecord = document.querySelector(
      ".top-up-history li:last-child button"
    ) as HTMLButtonElement;
    fireEvent.click(secondRecord);
    fireEvent.input(screen.getByLabelText("充值金额 (¥)"), {
      target: { value: "7" },
    });
    fireEvent.submit(
      screen.getByRole("button", { name: "保存" }).closest("form")!
    );
    expect(await screen.findByText("¥7.00")).toBeTruthy();

    const deleteButton = document.querySelector(
      ".top-up-history li:last-child button.danger"
    ) as HTMLButtonElement;
    fireEvent.click(deleteButton);
    expect(await screen.findByRole("status")).toHaveTextContent(
      "充值记录已删除"
    );
    expect(
      fetchMock.mock.calls.some(
        ([url, init]) =>
          String(url).endsWith("/top-ups/second") && init?.method === "DELETE"
      )
    ).toBe(true);
  });

  it("displays and saves top-up times in the local time zone", async () => {
    vi.stubEnv("TZ", "America/Los_Angeles");
    const original = subscription({
      id: "prepaid",
      name: "Prepaid",
      subscriptionType: "one-time",
      price: 10,
      topUps: [
        { id: "first", amount: 10, occurredAt: "2026-02-01T00:30:00.000Z" },
      ],
    });
    const updated = {
      ...original,
      topUps: [
        { id: "first", amount: 10, occurredAt: "2026-02-01T01:45:00.000Z" },
      ],
    };
    const fetchMock = stubFetch({
      ...baseStubs([original]),
      "PUT /api/subscriptions/prepaid/top-ups/first": { body: updated },
    });
    renderAt("/subscriptions");

    await screen.findByRole("heading", { name: "Prepaid" });
    fireEvent.click(screen.getByRole("button", { name: "展开详情" }));
    fireEvent.click(document.querySelector(".top-up-history button")!);
    const occurredAt = screen.getByLabelText("发生时间") as HTMLInputElement;
    expect(occurredAt.value).toBe("2026-01-31T16:30");

    fireEvent.input(occurredAt, { target: { value: "" } });
    expect(occurredAt.value).toBe("");
    fireEvent.submit(occurredAt.closest("form")!);
    expect(await screen.findByRole("dialog")).toHaveTextContent(
      "请输入有效的充值金额和时间"
    );

    fireEvent.input(occurredAt, {
      target: { value: "2026-01-31T17:45" },
    });
    fireEvent.submit(occurredAt.closest("form")!);

    expect(await screen.findByRole("status")).toHaveTextContent(
      "充值记录已保存"
    );
    const updateCall = fetchMock.mock.calls.find(
      ([url, init]) =>
        String(url).endsWith("/top-ups/first") && init?.method === "PUT"
    );
    expect(JSON.parse(String(updateCall?.[1]?.body))).toMatchObject({
      occurredAt: "2026-02-01T01:45:00.000Z",
    });
  });

  it("keeps delete feedback visible after removing the final top-up", async () => {
    const original = subscription({
      id: "prepaid",
      name: "Prepaid",
      subscriptionType: "one-time",
      price: 10,
      balance: 0,
      topUps: [
        { id: "only", amount: 10, occurredAt: "2026-01-01T00:00:00.000Z" },
      ],
    });
    const deleted = { ...original, price: 0, topUps: [] };
    stubFetch({
      ...baseStubs([original]),
      "DELETE /api/subscriptions/prepaid/top-ups/only": { body: deleted },
    });
    renderAt("/subscriptions");

    await screen.findByRole("heading", { name: "Prepaid" });
    fireEvent.click(screen.getByRole("button", { name: "展开详情" }));
    const deleteButton = document.querySelector(
      ".top-up-history button.danger"
    ) as HTMLButtonElement;
    deleteButton.focus();
    fireEvent.click(deleteButton);

    const status = await screen.findByRole("status");
    expect(status).toHaveTextContent("充值记录已删除");
    expect(status.closest(".cell-quota")).toBeTruthy();
    expect(document.querySelector(".top-up-history ul")).toBeNull();
    expect(document.activeElement).toBe(
      screen.getByRole("button", { name: "更多" })
    );
  });

  it("keeps keyboard focus inside the top-up dialog and returns it on Escape", async () => {
    stubFetch(
      baseStubs([
        subscription({
          id: "prepaid",
          name: "Prepaid",
          subscriptionType: "one-time",
          topUps: [],
        }),
      ])
    );
    renderAt("/subscriptions");

    await screen.findByRole("heading", { name: "Prepaid" });
    const trigger = screen.getByRole("button", { name: "更多" });
    fireEvent.click(trigger);
    fireEvent.click(screen.getByRole("button", { name: "追加充值" }));

    const dialog = screen.getByRole("dialog", { name: "追加充值" });
    const amount = screen.getByLabelText("充值金额 (¥)");
    await waitFor(() => expect(document.activeElement).toBe(amount));
    screen.getByRole("button", { name: "保存" }).focus();
    fireEvent.keyDown(dialog, { key: "Tab" });
    expect(document.activeElement).toBe(amount);

    fireEvent.keyDown(dialog, { key: "Escape" });
    expect(screen.queryByRole("dialog")).toBeNull();
    await waitFor(() => expect(document.activeElement).toBe(trigger));
  });

  it("renders subscriptions and their tags from the API", async () => {
    stubFetch(baseStubs([subscription()]));
    renderAt("/subscriptions");

    expect(
      await screen.findByRole("heading", { name: "Kimi Code" })
    ).toBeTruthy();
    expect(await screen.findByText("月之暗面")).toBeTruthy();
    expect(screen.getByText("稳定")).toBeTruthy();
    expect(screen.getByText("¥20.00/月")).toBeTruthy();
  });

  it("shows recharge history, cumulative top-ups, and current balance separately", async () => {
    const prepaid = subscription({
      id: "prepaid",
      name: "Prepaid",
      subscriptionType: "one-time",
      billingCycle: undefined,
      price: 300,
      balance: 150,
      topUps: [
        { id: "new", amount: 100, occurredAt: "2025-03-01T00:00:00.000Z" },
        { id: "middle", amount: 100, occurredAt: "2025-02-01T00:00:00.000Z" },
        { id: "old", amount: 100, occurredAt: "2025-01-01T00:00:00.000Z" },
      ],
    });
    stubFetch(baseStubs([prepaid]));

    renderAt("/subscriptions");

    expect(
      await screen.findByRole("heading", { name: "Prepaid" })
    ).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "展开详情" }));
    expect(screen.getByRole("heading", { name: "充值记录" })).toBeTruthy();
    expect(screen.getAllByText("¥100.00")).toHaveLength(3);
    const displayedDates = screen.getAllByText(/2025/);
    expect(displayedDates).toHaveLength(3);
    expect(displayedDates.map((date) => date.getAttribute("datetime"))).toEqual(
      [
        "2025-01-01T00:00:00.000Z",
        "2025-02-01T00:00:00.000Z",
        "2025-03-01T00:00:00.000Z",
      ]
    );
    expect(screen.getAllByText("¥300.00")).toHaveLength(2);
    expect(screen.getAllByText("¥150.00")).toHaveLength(2);
    expect(screen.getByText(/当前可用余额/)).toBeTruthy();
  });

  it("keeps the derived cumulative amount read-only in the one-time edit form", async () => {
    stubFetch(
      baseStubs([
        subscription({
          id: "prepaid",
          name: "Prepaid",
          subscriptionType: "one-time",
          price: 300,
          topUps: [
            {
              id: "historical",
              amount: 300,
              occurredAt: "2025-01-01T00:00:00.000Z",
            },
          ],
        }),
      ])
    );
    renderAt("/subscriptions");

    await screen.findByRole("heading", { name: "Prepaid" });
    fireEvent.click(screen.getByRole("button", { name: "更多" }));
    fireEvent.click(screen.getByRole("button", { name: "编辑" }));

    const amount = screen.getByLabelText(/^累计充值 \(¥\)/) as HTMLInputElement;
    expect(amount.readOnly).toBe(true);
    expect(amount.value).toBe("300");
  });

  it("creates a subscription and reuses an existing tag id", async () => {
    const created = subscription({
      id: "sub-new",
      name: "新订阅",
      subscriptionType: "one-time",
      planId: undefined,
      price: 50,
      tagIds: ["tag-1"],
      topUps: [
        {
          id: "top-up-1",
          amount: 50,
          occurredAt: "2026-12-06T10:00:00.000Z",
        },
      ],
    });
    const fetchMock = stubFetch({
      ...baseStubs([]),
      "POST /api/subscriptions": { status: 201, body: created },
    });

    renderAt("/subscriptions");
    fireEvent.click(await screen.findByRole("button", { name: "添加订阅" }));

    fireEvent.input(screen.getByPlaceholderText("输入订阅名称"), {
      target: { value: "新订阅" },
    });
    fireEvent.change(screen.getByLabelText("订阅类型 *"), {
      target: { value: "one-time" },
    });
    fireEvent.input(screen.getByLabelText(/充值金额/), {
      target: { value: "50" },
    });
    const tagInput = screen.getByPlaceholderText("输入或选择标签");
    fireEvent.input(tagInput, { target: { value: "稳定" } });
    fireEvent.keyDown(tagInput, { key: "Enter" });
    fireEvent.submit(document.querySelector("form")!);

    expect(await screen.findByRole("heading", { name: "新订阅" })).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "展开详情" }));
    expect(screen.getByRole("heading", { name: "充值记录" })).toBeTruthy();
    expect(screen.getAllByText("¥50.00").length).toBeGreaterThanOrEqual(2);

    const call = fetchMock.mock.calls.find(
      ([url, init]) =>
        String(url).endsWith("/api/subscriptions") && init?.method === "POST"
    );
    const body = JSON.parse(String(call?.[1]?.body));
    expect(body).toMatchObject({
      name: "新订阅",
      subscriptionType: "one-time",
      price: 50,
      category: "官方订阅",
      tagNames: ["稳定"],
    });
  });

  it("pauses an active subscription through the status route", async () => {
    const fetchMock = stubFetch({
      ...baseStubs([subscription()]),
      "PUT /api/subscriptions/sub-1": {
        body: subscription({ status: "paused" }),
      },
    });

    renderAt("/subscriptions");
    fireEvent.click(await screen.findByRole("button", { name: "活跃" }));

    await waitFor(() => {
      const call = fetchMock.mock.calls.find(
        ([url, init]) =>
          String(url).endsWith("/api/subscriptions/sub-1") &&
          init?.method === "PUT"
      );
      expect(call).toBeTruthy();
      expect(JSON.parse(String(call?.[1]?.body))).toEqual({ status: "paused" });
    });
    expect(await screen.findByRole("button", { name: "暂停" })).toBeTruthy();
  });

  it("deletes a subscription after two confirmations", async () => {
    const fetchMock = stubFetch({
      ...baseStubs([subscription()]),
      "DELETE /api/subscriptions/sub-1": { body: { success: true } },
    });

    renderAt("/subscriptions");
    fireEvent.click(await screen.findByRole("button", { name: "更多" }));
    fireEvent.click(screen.getByRole("button", { name: "删除" }));
    fireEvent.click(screen.getByRole("button", { name: "继续删除" }));
    fireEvent.click(screen.getByRole("button", { name: "确认删除" }));

    await waitFor(() => {
      expect(
        fetchMock.mock.calls.some(
          ([url, init]) =>
            String(url).endsWith("/api/subscriptions/sub-1") &&
            init?.method === "DELETE"
        )
      ).toBe(true);
    });
    await waitFor(() =>
      expect(screen.queryByRole("heading", { name: "Kimi Code" })).toBeNull()
    );
  });
});

describe("订阅列表页收尾（#40）", () => {
  afterEach(() => {
    window.localStorage.clear();
  });

  it("restores and persists the category and status filters", async () => {
    window.localStorage.setItem("selectedCategory", "中转站");
    window.localStorage.setItem("selectedStatuses", JSON.stringify(["paused"]));
    stubFetch(
      baseStubs([
        subscription({
          id: "hidden-cat",
          name: "分类不符",
          category: "官方订阅",
        }),
        subscription({
          id: "hidden-status",
          name: "状态不符",
          category: "中转站",
        }),
        subscription({
          id: "shown",
          name: "命中筛选",
          category: "中转站",
          status: "paused",
        }),
      ])
    );

    renderAt("/subscriptions");

    expect(
      await screen.findByRole("heading", { name: "命中筛选" })
    ).toBeTruthy();
    expect(screen.queryByRole("heading", { name: "分类不符" })).toBeNull();
    expect(screen.queryByRole("heading", { name: "状态不符" })).toBeNull();
    expect((screen.getByLabelText("分类筛选") as HTMLSelectElement).value).toBe(
      "中转站"
    );
    expect(
      (screen.getByRole("checkbox", { name: "暂停" }) as HTMLInputElement)
        .checked
    ).toBe(true);

    fireEvent.change(screen.getByLabelText("分类筛选"), {
      target: { value: "all" },
    });
    expect(window.localStorage.getItem("selectedCategory")).toBe("all");

    fireEvent.click(screen.getByRole("checkbox", { name: "暂停" }));
    expect(
      JSON.parse(window.localStorage.getItem("selectedStatuses") ?? "null")
    ).toEqual([]);
  });

  it("filters rows by the title-row search box (name or provider)", async () => {
    stubFetch(
      baseStubs([
        subscription({ id: "a", name: "Kimi Code", provider: "moonshot" }),
        subscription({ id: "b", name: "Claude Pro", provider: "openai" }),
      ])
    );

    renderAt("/subscriptions");

    expect(
      await screen.findByRole("heading", { name: "Kimi Code" })
    ).toBeTruthy();
    expect(screen.getByRole("heading", { name: "Claude Pro" })).toBeTruthy();

    fireEvent.input(screen.getByLabelText("搜索订阅"), {
      target: { value: "kimi" },
    });
    expect(screen.getByRole("heading", { name: "Kimi Code" })).toBeTruthy();
    expect(screen.queryByRole("heading", { name: "Claude Pro" })).toBeNull();

    fireEvent.input(screen.getByLabelText("搜索订阅"), {
      target: { value: "OpenAI" },
    });
    expect(screen.queryByRole("heading", { name: "Kimi Code" })).toBeNull();
    expect(screen.getByRole("heading", { name: "Claude Pro" })).toBeTruthy();

    fireEvent.input(screen.getByLabelText("搜索订阅"), {
      target: { value: "" },
    });
    expect(screen.getByRole("heading", { name: "Kimi Code" })).toBeTruthy();
    expect(screen.getByRole("heading", { name: "Claude Pro" })).toBeTruthy();
  });

  it("tells a filtered-out list apart from an empty ledger and recovers", async () => {
    stubFetch(baseStubs([subscription({ id: "a", name: "Kimi Code" })]));

    renderAt("/subscriptions");

    expect(
      await screen.findByRole("heading", { name: "Kimi Code" })
    ).toBeTruthy();

    // A search with no matches is a filter problem, not missing data.
    fireEvent.input(screen.getByLabelText("搜索订阅"), {
      target: { value: "不存在的服务" },
    });
    expect(screen.getByText("没有符合条件的订阅。")).toBeTruthy();
    expect(screen.getByRole("button", { name: "清除筛选" })).toBeTruthy();
    expect(screen.queryByRole("heading", { name: "Kimi Code" })).toBeNull();

    fireEvent.click(screen.getByRole("button", { name: "清除筛选" }));
    expect(
      await screen.findByRole("heading", { name: "Kimi Code" })
    ).toBeTruthy();
  });

  it("shows stats for the filtered set and the shared page shell", async () => {
    stubFetch(
      baseStubs([
        subscription({ id: "m", name: "月度订阅", price: 20 }),
        subscription({
          id: "t",
          name: "一次性订阅",
          subscriptionType: "one-time",
          price: 70,
          balance: 50,
        }),
      ])
    );

    renderAt("/subscriptions");

    expect(
      await screen.findByRole("heading", { name: "月度订阅" })
    ).toBeTruthy();
    expect(screen.getByText("¥20.00/月")).toBeTruthy();
    expect(
      screen.getByRole("link", { name: "订阅" }).getAttribute("aria-current")
    ).toBe("page");
    expect(screen.getByText("月度总支出")).toBeTruthy();
    expect(screen.getByText("¥20.00")).toBeTruthy();
    const oneTimeStats = screen
      .getByRole("heading", { name: "累计充值" })
      .closest("article");
    expect(oneTimeStats?.textContent).toContain("¥70.00");
    expect(oneTimeStats?.textContent).toContain("¥50.00");
  });
});
