// Page-level coverage for provider management (#52) on top of the read-only
// registry view (#43): identity, capability badges, plan rows, the unregistered
// provider section, create/edit/disable/enable/delete/restore and the
// referenced-provider refusal that lists subscription and tool names.

import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@solidjs/testing-library";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ProvidersPage } from "./ProvidersPage";
import { stubFetch } from "../test-utils";

function makeProvider(overrides: Record<string, unknown> = {}) {
  return {
    id: "anthropic",
    name: "Anthropic",
    description: "Claude 系列",
    website: "https://anthropic.com",
    enabled: true,
    isBuiltin: true,
    supportsBalanceQuery: false,
    supportsUsageQuery: false,
    supportsModelsQuery: false,
    subscriptionCount: 0,
    toolCount: 0,
    ...overrides,
  };
}

function routes(
  providers: unknown[],
  unregistered: unknown[] = []
): Record<string, { body: unknown }> {
  return {
    "GET /api/providers": { body: providers },
    "GET /api/providers/unregistered": { body: unregistered },
  };
}

function cardFor(name: string): HTMLElement {
  const card = screen.getByText(name).closest("article");
  if (!card) throw new Error(`no provider card for ${name}`);
  return card;
}

function dialogForm(): HTMLFormElement {
  const dialog = screen.getByRole("dialog");
  const form = dialog.querySelector("form");
  if (!form) throw new Error("dialog has no form");
  return form;
}

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe("ProvidersPage", () => {
  it("renders provider identity, reference counts and the website link", async () => {
    stubFetch(
      routes(
        [
          makeProvider({
            subscriptionCount: 2,
            toolCount: 1,
            balanceApiUrl: "https://api.anthropic.com/balance",
          }),
        ],
        []
      )
    );

    render(() => <ProvidersPage />);

    await waitFor(() => expect(screen.getByText("Anthropic")).toBeTruthy());
    expect(screen.getByText("anthropic")).toBeTruthy();
    expect(screen.getByText("Claude 系列")).toBeTruthy();
    expect(screen.getByText(/2 个订阅.*1 个工具/)).toBeTruthy();
    expect(
      screen
        .getByRole("link", { name: "https://anthropic.com" })
        .getAttribute("href")
    ).toBe("https://anthropic.com");
    expect(
      screen
        .getByRole("link", { name: "https://api.anthropic.com/balance" })
        .getAttribute("href")
    ).toBe("https://api.anthropic.com/balance");
  });

  it("shows a badge for each supported capability query", async () => {
    stubFetch(
      routes([
        makeProvider({
          id: "all-capabilities",
          name: "全能服务商",
          supportsBalanceQuery: true,
          supportsUsageQuery: true,
          supportsModelsQuery: true,
        }),
        makeProvider({ id: "plain", name: "普通服务商" }),
      ])
    );

    render(() => <ProvidersPage />);

    await waitFor(() => expect(screen.getByText("全能服务商")).toBeTruthy());
    expect(screen.getByText("支持余额查询")).toBeTruthy();
    expect(screen.getByText("支持用量查询")).toBeTruthy();
    expect(screen.getByText("支持模型查询")).toBeTruthy();

    // The second provider supports nothing, so each badge appears exactly once.
    expect(screen.getAllByText("支持余额查询")).toHaveLength(1);
    expect(screen.getAllByText("支持用量查询")).toHaveLength(1);
    expect(screen.getAllByText("支持模型查询")).toHaveLength(1);
  });

  it("lists plans with their own capability URLs", async () => {
    stubFetch(
      routes([
        makeProvider({
          plans: [
            {
              id: "pro",
              name: "Pro 方案",
              usageApiUrl: "https://api.anthropic.com/pro/usage",
              modelsApiUrl: "https://api.anthropic.com/pro/models",
            },
          ],
        }),
      ])
    );

    render(() => <ProvidersPage />);

    await waitFor(() => expect(screen.getByText("Pro 方案")).toBeTruthy());
    expect(screen.getByText("pro")).toBeTruthy();
    expect(
      screen
        .getByRole("link", { name: "https://api.anthropic.com/pro/usage" })
        .getAttribute("href")
    ).toBe("https://api.anthropic.com/pro/usage");
    expect(
      screen
        .getByRole("link", { name: "https://api.anthropic.com/pro/models" })
        .getAttribute("href")
    ).toBe("https://api.anthropic.com/pro/models");
  });

  it("renders custom provider names that are in use but unregistered", async () => {
    stubFetch(
      routes(
        [makeProvider()],
        [
          { name: "某中转站", count: 7 },
          { name: "朋友合租", count: 2 },
        ]
      )
    );

    render(() => <ProvidersPage />);

    await waitFor(() => expect(screen.getByText("某中转站")).toBeTruthy());
    expect(screen.getByText("7 次使用")).toBeTruthy();
    expect(screen.getByText("朋友合租")).toBeTruthy();
    expect(screen.getByText("2 次使用")).toBeTruthy();
  });

  it("shows the empty state when no custom provider name is in use", async () => {
    stubFetch(routes([makeProvider()], []));

    render(() => <ProvidersPage />);

    await waitFor(() =>
      expect(screen.getByText("暂无使用中的自定义提供商名称。")).toBeTruthy()
    );
  });

  it("shows built-in credential fields, plans and capabilities as read-only", async () => {
    stubFetch(
      routes([
        makeProvider({
          supportsUsageQuery: true,
          credentialFields: [
            { key: "apiKey", label: "API Key", type: "password" },
          ],
          plans: [{ id: "kimi-code", name: "Kimi Code" }],
        }),
        makeProvider({ id: "relay", name: "我的中转", isBuiltin: false }),
      ])
    );

    render(() => <ProvidersPage />);

    await waitFor(() => expect(screen.getByText("Anthropic")).toBeTruthy());
    const builtinCard = cardFor("Anthropic");
    expect(within(builtinCard).getByText(/由内置实现定义/)).toBeTruthy();
    expect(within(builtinCard).getByText(/API Key/)).toBeTruthy();
    expect(within(builtinCard).getByText("Kimi Code")).toBeTruthy();
    expect(within(builtinCard).getByText("内置提供商")).toBeTruthy();
    // Read-only: no inputs or selects inside a built-in provider card.
    expect(
      builtinCard.querySelectorAll("input, select, textarea")
    ).toHaveLength(0);
    expect(
      within(builtinCard).getByRole("button", { name: "恢复默认" })
    ).toBeTruthy();

    const customCard = cardFor("我的中转");
    expect(within(customCard).getByText("自定义提供商")).toBeTruthy();
    expect(
      within(customCard).queryByRole("button", { name: "恢复默认" })
    ).toBeNull();
  });

  it("creates a custom provider from the header dialog", async () => {
    let postedBody: unknown = null;
    const fetchMock = stubFetch({
      ...routes([makeProvider()]),
      "POST /api/providers": (init) => {
        postedBody = JSON.parse(String(init?.body));
        return {
          status: 201,
          body: {
            id: "my-relay",
            name: "我的中转",
            description: "自建 API",
            website: "https://relay.example.com",
            enabled: true,
            isBuiltin: false,
          },
        };
      },
    });

    render(() => <ProvidersPage />);
    await waitFor(() => expect(screen.getByText("Anthropic")).toBeTruthy());

    fireEvent.click(screen.getByRole("button", { name: "新建提供商" }));
    fireEvent.input(screen.getByLabelText("ID *"), {
      target: { value: "my-relay" },
    });
    fireEvent.input(screen.getByLabelText("名称 *"), {
      target: { value: " 我的中转 " },
    });
    fireEvent.input(screen.getByLabelText("描述"), {
      target: { value: "自建 API" },
    });
    fireEvent.input(screen.getByLabelText("网站"), {
      target: { value: "https://relay.example.com" },
    });
    fireEvent.submit(dialogForm());

    await waitFor(() => expect(screen.getByText("我的中转")).toBeTruthy());
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(postedBody).toEqual({
      id: "my-relay",
      name: "我的中转",
      description: "自建 API",
      website: "https://relay.example.com",
      subscriptionTypes: ["recurring", "one-time"],
      credentialFields: [],
      capabilities: {
        usage: { supported: false, adapter: "" },
        balance: { supported: false, adapter: "" },
        models: { supported: false },
      },
      modelsApiUrl: "",
    });
    const createdCard = cardFor("我的中转");
    expect(within(createdCard).getByText("自定义提供商")).toBeTruthy();
    expect(
      fetchMock.mock.calls.some(([path, init]) => {
        const requestInit = init as RequestInit | undefined;
        return path === "/api/providers" && requestInit?.method === "POST";
      })
    ).toBe(true);
  });

  it("shows the server error inside the create dialog and keeps it open", async () => {
    stubFetch({
      ...routes([makeProvider()]),
      "POST /api/providers": {
        status: 409,
        body: { error: "Provider id already exists" },
      },
    });

    render(() => <ProvidersPage />);
    await waitFor(() => expect(screen.getByText("Anthropic")).toBeTruthy());

    fireEvent.click(screen.getByRole("button", { name: "新建提供商" }));
    fireEvent.input(screen.getByLabelText("ID *"), {
      target: { value: "openai" },
    });
    fireEvent.input(screen.getByLabelText("名称 *"), {
      target: { value: "重复" },
    });
    fireEvent.submit(dialogForm());

    await waitFor(() =>
      expect(screen.getByText("Provider id already exists")).toBeTruthy()
    );
    expect(screen.getByRole("dialog")).toBeTruthy();
  });

  it("edits a provider's display info without changing its id", async () => {
    const anthropic = makeProvider();
    let putBody: unknown = null;
    const fetchMock = stubFetch({
      ...routes([anthropic]),
      "PUT /api/providers/anthropic": (init) => {
        putBody = JSON.parse(String(init?.body));
        return {
          body: {
            ...anthropic,
            name: "Anthropic 自建",
            description: "改过的描述",
          },
        };
      },
    });

    render(() => <ProvidersPage />);
    await waitFor(() => expect(screen.getByText("Anthropic")).toBeTruthy());

    fireEvent.click(
      within(cardFor("Anthropic")).getByRole("button", { name: "编辑" })
    );
    expect((screen.getByLabelText("名称 *") as HTMLInputElement).value).toBe(
      "Anthropic"
    );
    expect(screen.queryByLabelText("ID *")).toBeNull();
    fireEvent.input(screen.getByLabelText("名称 *"), {
      target: { value: "Anthropic 自建" },
    });
    fireEvent.input(screen.getByLabelText("描述"), {
      target: { value: "改过的描述" },
    });
    fireEvent.submit(dialogForm());

    await waitFor(() =>
      expect(screen.getByText("Anthropic 自建")).toBeTruthy()
    );
    expect(putBody).toEqual({
      name: "Anthropic 自建",
      description: "改过的描述",
      website: "https://anthropic.com",
      subscriptionTypes: ["recurring", "one-time"],
    });
    expect(
      fetchMock.mock.calls.some(
        ([path, init]) =>
          path === "/api/providers/anthropic" &&
          (init as RequestInit | undefined)?.method === "PUT"
      )
    ).toBe(true);
  });

  it("disables and re-enables a provider", async () => {
    const anthropic = makeProvider();
    stubFetch({
      ...routes([anthropic]),
      "PUT /api/providers/anthropic": (init) => {
        const updates = JSON.parse(String(init?.body));
        return { body: { ...anthropic, ...updates } };
      },
    });

    render(() => <ProvidersPage />);
    await waitFor(() => expect(screen.getByText("Anthropic")).toBeTruthy());

    fireEvent.click(
      within(cardFor("Anthropic")).getByRole("button", { name: "停用" })
    );
    await waitFor(() =>
      expect(
        within(cardFor("Anthropic")).getByRole("button", { name: "启用" })
      ).toBeTruthy()
    );
    expect(within(cardFor("Anthropic")).getByText("已停用")).toBeTruthy();

    fireEvent.click(
      within(cardFor("Anthropic")).getByRole("button", { name: "启用" })
    );
    await waitFor(() =>
      expect(
        within(cardFor("Anthropic")).getByRole("button", { name: "停用" })
      ).toBeTruthy()
    );
    expect(within(cardFor("Anthropic")).queryByText("已停用")).toBeNull();
  });

  it("deletes an unreferenced provider after confirmation", async () => {
    vi.spyOn(window, "confirm").mockReturnValue(true);
    const fetchMock = stubFetch({
      ...routes([
        makeProvider(),
        makeProvider({ id: "relay", name: "我的中转", isBuiltin: false }),
      ]),
      "DELETE /api/providers/relay": { body: { success: true } },
    });

    render(() => <ProvidersPage />);
    await waitFor(() => expect(screen.getByText("我的中转")).toBeTruthy());

    fireEvent.click(
      within(cardFor("我的中转")).getByRole("button", { name: "删除" })
    );

    await waitFor(() => expect(screen.queryByText("我的中转")).toBeNull());
    expect(
      fetchMock.mock.calls.some(
        ([path, init]) =>
          path === "/api/providers/relay" &&
          (init as RequestInit | undefined)?.method === "DELETE"
      )
    ).toBe(true);
  });

  it("refuses deletion of a referenced provider and lists subscription and tool names", async () => {
    vi.spyOn(window, "confirm").mockReturnValue(true);
    stubFetch({
      ...routes([makeProvider({ id: "deepseek", name: "DeepSeek" })]),
      "DELETE /api/providers/deepseek": {
        status: 409,
        body: {
          error: "Provider is referenced by subscriptions or tools",
          subscriptions: [{ id: "sub-1", name: "我的 DeepSeek" }],
          tools: [{ id: "tool-1", name: "DeepSeek 工具" }],
        },
      },
    });

    render(() => <ProvidersPage />);
    await waitFor(() => expect(screen.getByText("DeepSeek")).toBeTruthy());

    fireEvent.click(
      within(cardFor("DeepSeek")).getByRole("button", { name: "删除" })
    );

    await waitFor(() => expect(screen.getByText(/我的 DeepSeek/)).toBeTruthy());
    const alert = screen.getByRole("alert");
    expect(alert.textContent).toContain("我的 DeepSeek");
    expect(alert.textContent).toContain("DeepSeek 工具");
    // The provider stays in the list because deletion was refused.
    expect(cardFor("DeepSeek")).toBeTruthy();
  });

  it("marks a deleted built-in provider and restores it to initial data", async () => {
    const anthropic = makeProvider();
    const fetchMock = stubFetch({
      ...routes([{ ...anthropic, deleted: true }]),
      "POST /api/providers/anthropic/restore": {
        body: {
          id: "anthropic",
          name: "Anthropic",
          description: "Claude 系列",
          website: "https://anthropic.com",
          enabled: true,
          isBuiltin: true,
        },
      },
    });

    render(() => <ProvidersPage />);
    await waitFor(() => expect(screen.getByText("Anthropic")).toBeTruthy());
    expect(String(fetchMock.mock.calls[0][0])).toContain("includeDeleted=1");

    const deletedCard = cardFor("Anthropic");
    expect(within(deletedCard).getByText("已删除")).toBeTruthy();
    expect(
      within(deletedCard).queryByRole("button", { name: "编辑" })
    ).toBeNull();
    fireEvent.click(
      within(deletedCard).getByRole("button", { name: "恢复默认" })
    );

    await waitFor(() =>
      expect(within(cardFor("Anthropic")).queryByText("已删除")).toBeNull()
    );
    expect(
      within(cardFor("Anthropic")).getByRole("button", { name: "编辑" })
    ).toBeTruthy();
  });

  it("creates a provider from an unregistered name with the name prefilled", async () => {
    let postedBody: unknown = null;
    stubFetch({
      ...routes([makeProvider()], [{ name: "某中转站", count: 5 }]),
      "POST /api/providers": (init) => {
        postedBody = JSON.parse(String(init?.body));
        return {
          status: 201,
          body: {
            id: "some-relay",
            name: "某中转站",
            description: "",
            website: "",
            enabled: true,
            isBuiltin: false,
          },
        };
      },
    });

    render(() => <ProvidersPage />);
    await waitFor(() => expect(screen.getByText("某中转站")).toBeTruthy());

    fireEvent.click(screen.getByRole("button", { name: "创建为提供商" }));
    expect((screen.getByLabelText("名称 *") as HTMLInputElement).value).toBe(
      "某中转站"
    );
    fireEvent.input(screen.getByLabelText("ID *"), {
      target: { value: "some-relay" },
    });
    fireEvent.submit(dialogForm());

    await waitFor(() => expect(screen.getByText("自定义提供商")).toBeTruthy());
    expect(postedBody).toEqual({
      id: "some-relay",
      name: "某中转站",
      description: "",
      website: "",
      subscriptionTypes: ["recurring", "one-time"],
      credentialFields: [],
      capabilities: {
        usage: { supported: false, adapter: "" },
        balance: { supported: false, adapter: "" },
        models: { supported: false },
      },
      modelsApiUrl: "",
    });
  });

  it("shows subscription types and required credential markers on the card", async () => {
    stubFetch(
      routes([
        makeProvider({
          id: "relay",
          name: "我的中转",
          isBuiltin: false,
          subscriptionTypes: ["recurring"],
          credentialFields: [
            {
              key: "apiKey",
              label: "API Key",
              type: "password",
              required: true,
            },
          ],
        }),
      ])
    );

    render(() => <ProvidersPage />);
    await waitFor(() => expect(screen.getByText("我的中转")).toBeTruthy());
    const card = cardFor("我的中转");
    expect(within(card).getByText(/订阅类型：周期性/)).toBeTruthy();
    expect(within(card).queryByText(/一次性/)).toBeNull();
    expect(within(card).getByText(/必填/)).toBeTruthy();
  });

  it("edits custom provider declarations and models URL", async () => {
    const relay = makeProvider({
      id: "relay",
      name: "我的中转",
      isBuiltin: false,
      subscriptionTypes: ["recurring", "one-time"],
      credentialFields: [
        { key: "apiKey", label: "API Key", type: "password", required: true },
      ],
      capabilities: {
        usage: { supported: false },
        balance: { supported: false },
        models: { supported: false },
      },
      supportsUsageQuery: false,
      supportsBalanceQuery: false,
      supportsModelsQuery: false,
    });
    let putBody: Record<string, unknown> | null = null;
    stubFetch({
      ...routes([relay]),
      "PUT /api/providers/relay": (init) => {
        putBody = JSON.parse(String(init?.body));
        return {
          body: {
            ...relay,
            subscriptionTypes: ["recurring"],
            credentialFields: [
              {
                key: "apiKey",
                label: "API Key",
                type: "password",
                required: true,
              },
              { key: "region", label: "Region", type: "text", required: false },
            ],
            capabilities: {
              usage: { supported: true, adapter: "script" },
              balance: { supported: false },
              models: { supported: true, adapter: "openai-compatible" },
            },
            modelsApiUrl: "https://relay.example.com/v1/models",
            supportsUsageQuery: true,
            supportsModelsQuery: true,
          },
        };
      },
    });

    render(() => <ProvidersPage />);
    await waitFor(() => expect(screen.getByText("我的中转")).toBeTruthy());
    fireEvent.click(
      within(cardFor("我的中转")).getByRole("button", { name: "编辑" })
    );
    const dialog = screen.getByRole("dialog") as HTMLElement;
    fireEvent.click(within(dialog).getByLabelText("一次性"));
    fireEvent.click(within(dialog).getByLabelText("支持用量查询"));
    fireEvent.input(
      within(dialog).getByLabelText("模型查询 API（OpenAI 兼容）"),
      {
        target: { value: "https://relay.example.com/v1/models" },
      }
    );
    fireEvent.click(
      within(dialog).getByRole("button", { name: "添加凭据字段" })
    );
    fireEvent.input(within(dialog).getAllByLabelText("字段键")[1], {
      target: { value: "region" },
    });
    fireEvent.input(within(dialog).getAllByLabelText("字段标签")[1], {
      target: { value: "Region" },
    });
    fireEvent.change(within(dialog).getAllByLabelText("字段类型")[1], {
      target: { value: "text" },
    });
    fireEvent.submit(dialogForm());

    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(putBody).toEqual({
      name: "我的中转",
      description: "Claude 系列",
      website: "https://anthropic.com",
      subscriptionTypes: ["recurring"],
      credentialFields: [
        { key: "apiKey", label: "API Key", type: "password", required: true },
        { key: "region", label: "Region", type: "text", required: false },
      ],
      capabilities: {
        usage: { supported: true, adapter: "script" },
        balance: { supported: false, adapter: "" },
        models: { supported: false },
      },
      modelsApiUrl: "https://relay.example.com/v1/models",
    });
    const card = cardFor("我的中转");
    expect(within(card).getByText(/订阅类型：周期性/)).toBeTruthy();
    expect(within(card).getByText(/Region/)).toBeTruthy();
  });

  it("lists conflicting subscriptions when narrowing subscription types is rejected", async () => {
    const relay = makeProvider({
      id: "relay",
      name: "我的中转",
      isBuiltin: false,
      subscriptionTypes: ["recurring", "one-time"],
    });
    stubFetch({
      ...routes([relay]),
      "PUT /api/providers/relay": {
        status: 409,
        body: {
          error:
            "Provider subscription types do not cover existing subscriptions",
          subscriptions: [
            { id: "sub-1", name: "按次订阅" },
            { id: "sub-2", name: "另一个按次订阅" },
          ],
        },
      },
    });

    render(() => <ProvidersPage />);
    await waitFor(() => expect(screen.getByText("我的中转")).toBeTruthy());
    fireEvent.click(
      within(cardFor("我的中转")).getByRole("button", { name: "编辑" })
    );
    const dialog = screen.getByRole("dialog") as HTMLElement;
    fireEvent.click(within(dialog).getByLabelText("一次性"));
    fireEvent.submit(dialogForm());

    await waitFor(() =>
      expect(within(dialog).getByRole("alert").textContent).toContain(
        "按次订阅"
      )
    );
    expect(within(dialog).getByRole("alert").textContent).toContain(
      "另一个按次订阅"
    );
    expect(screen.getByRole("dialog")).toBeTruthy();
  });

  it("keeps built-in provider declarations read-only inside the edit dialog", async () => {
    stubFetch(routes([makeProvider()]));
    render(() => <ProvidersPage />);
    await waitFor(() => expect(screen.getByText("Anthropic")).toBeTruthy());
    fireEvent.click(
      within(cardFor("Anthropic")).getByRole("button", { name: "编辑" })
    );
    const dialog = screen.getByRole("dialog") as HTMLElement;
    expect(within(dialog).getByText(/由内置实现定义/)).toBeTruthy();
    expect(within(dialog).queryByLabelText("支持用量查询")).toBeNull();
    expect(
      within(dialog).queryByLabelText("模型查询 API（OpenAI 兼容）")
    ).toBeNull();
    expect(
      within(dialog).queryByRole("button", { name: "添加凭据字段" })
    ).toBeNull();
    // Subscription types stay editable on built-ins.
    expect(within(dialog).getByLabelText("周期性")).toBeTruthy();
    expect(within(dialog).getByLabelText("一次性")).toBeTruthy();
  });
});
