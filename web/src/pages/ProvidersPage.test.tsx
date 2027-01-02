// Page-level coverage for provider management (#52) over the provider
// directory view (#43): identity, capability badges, plan rows, the unregistered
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
      expect(screen.getByText("暂无未注册的提供商名称。")).toBeTruthy()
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
      script: "",
      config: {},
      scriptTimeoutSeconds: 0,
      scriptMemoryMiB: 0,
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
      script: "",
      config: {},
      scriptTimeoutSeconds: 0,
      scriptMemoryMiB: 0,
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
      script: "",
      config: {},
      scriptTimeoutSeconds: 0,
      scriptMemoryMiB: 0,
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

  it("edits script adapter script, config and limits with a login template", async () => {
    const relay = makeProvider({
      id: "relay",
      name: "我的中转",
      isBuiltin: false,
      script: "",
      config: {},
      credentialFields: [
        { key: "token", label: "Token", type: "password", required: true },
      ],
      capabilities: {
        usage: { supported: true, adapter: "script" },
        balance: { supported: false },
        models: { supported: false },
      },
    });
    let putBody: Record<string, unknown> | null = null;
    stubFetch({
      ...routes([relay]),
      "PUT /api/providers/relay": (init) => {
        putBody = JSON.parse(String(init?.body));
        return { body: { ...relay, ...putBody } };
      },
    });

    render(() => <ProvidersPage />);
    await waitFor(() => expect(screen.getByText("我的中转")).toBeTruthy());
    fireEvent.click(
      within(cardFor("我的中转")).getByRole("button", { name: "编辑" })
    );
    const dialog = screen.getByRole("dialog") as HTMLElement;

    fireEvent.click(
      within(dialog).getByRole("button", { name: "插入脚本模板" })
    );
    const scriptInput = within(dialog).getByLabelText(
      "脚本"
    ) as HTMLTextAreaElement;
    expect(scriptInput.value).toContain("http.request");
    expect(scriptInput.value).toContain("set-cookie");
    expect(scriptInput.value).toContain("cookie");
    expect(scriptInput.value).toContain("provider.config");

    fireEvent.click(within(dialog).getByRole("button", { name: "添加配置项" }));
    fireEvent.input(within(dialog).getByLabelText("配置键"), {
      target: { value: "baseUrl" },
    });
    fireEvent.input(within(dialog).getByLabelText("配置值"), {
      target: { value: "https://relay.example.com" },
    });
    fireEvent.input(within(dialog).getByLabelText("脚本超时（秒）"), {
      target: { value: "15" },
    });
    fireEvent.input(within(dialog).getByLabelText("脚本内存上限（MiB）"), {
      target: { value: "48" },
    });
    fireEvent.submit(dialogForm());

    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(putBody).not.toBeNull();
    expect(putBody!.script).toBe(scriptInput.value);
    expect(putBody!.config).toEqual({ baseUrl: "https://relay.example.com" });
    expect(putBody!.scriptTimeoutSeconds).toBe(15);
    expect(putBody!.scriptMemoryMiB).toBe(48);
  });

  it("inserts a script template that compiles and strips a trailing slash", async () => {
    stubFetch(routes([makeProvider()]));
    render(() => <ProvidersPage />);
    await waitFor(() => expect(screen.getByText("Anthropic")).toBeTruthy());
    fireEvent.click(screen.getByRole("button", { name: "新建提供商" }));
    const dialog = screen.getByRole("dialog") as HTMLElement;
    fireEvent.click(
      within(dialog).getByRole("button", { name: "插入脚本模板" })
    );
    const scriptInput = within(dialog).getByLabelText(
      "脚本"
    ) as HTMLTextAreaElement;

    // The inserted script must keep the escaped regex: an unescaped `\/`
    // inside the template literal turned the regex into a `//` comment.
    expect(scriptInput.value).toContain('replace(/\\/$/, "")');
    expect(scriptInput.value).not.toContain("replace(//$/");
    // The template logs the quota request status so a first dry-run shows logs.
    expect(scriptInput.value).toMatch(/console\.log\([^)]*status/);
  });

  it("lists custom providers before built-ins on phones without reordering desktop", async () => {
    const providers = [
      makeProvider({ id: "builtin-a", name: "内置一" }),
      makeProvider({ id: "custom-a", name: "我的中转", isBuiltin: false }),
      makeProvider({ id: "builtin-b", name: "内置二" }),
      makeProvider({ id: "custom-b", name: "朋友合租", isBuiltin: false }),
    ];
    const setup = (phone: boolean) => {
      stubFetch(routes(providers));
      vi.stubGlobal("matchMedia", (query: string) => ({
        matches: phone && query === "(max-width: 720px)",
        media: query,
        onchange: null,
        addEventListener: vi.fn(),
        removeEventListener: vi.fn(),
        addListener: vi.fn(),
        removeListener: vi.fn(),
        dispatchEvent: vi.fn(),
      }));
      render(() => <ProvidersPage />);
    };
    const cardNames = () =>
      Array.from(document.querySelectorAll(".provider-card h3")).map(
        (heading) => heading.textContent
      );

    setup(true);
    await waitFor(() => expect(screen.getByText("我的中转")).toBeTruthy());
    // Custom providers come first on phones, built-ins keep their order.
    expect(cardNames()).toEqual(["我的中转", "朋友合租", "内置一", "内置二"]);

    cleanup();
    setup(false);
    await waitFor(() => expect(screen.getByText("内置一")).toBeTruthy());
    // Desktop keeps the registry order untouched.
    expect(cardNames()).toEqual(["内置一", "我的中转", "内置二", "朋友合租"]);
  });

  it("keeps credential and config inputs mounted while typing", async () => {
    stubFetch(routes([makeProvider()]));
    render(() => <ProvidersPage />);
    await waitFor(() => expect(screen.getByText("Anthropic")).toBeTruthy());
    fireEvent.click(screen.getByRole("button", { name: "新建提供商" }));
    const dialog = screen.getByRole("dialog") as HTMLElement;

    fireEvent.click(
      within(dialog).getByRole("button", { name: "添加凭据字段" })
    );
    const keyInput = within(dialog).getByLabelText(
      "字段键"
    ) as HTMLInputElement;
    keyInput.focus();
    fireEvent.input(keyInput, { target: { value: "user" } });
    expect(within(dialog).getByLabelText("字段键")).toBe(keyInput);
    expect(document.activeElement).toBe(keyInput);
    fireEvent.input(keyInput, { target: { value: "username" } });
    expect(keyInput.value).toBe("username");
    expect(within(dialog).getByLabelText("字段键")).toBe(keyInput);

    const labelInput = within(dialog).getByLabelText(
      "字段标签"
    ) as HTMLInputElement;
    labelInput.focus();
    fireEvent.input(labelInput, { target: { value: "用" } });
    expect(within(dialog).getByLabelText("字段标签")).toBe(labelInput);
    expect(document.activeElement).toBe(labelInput);
    fireEvent.input(labelInput, { target: { value: "用户名" } });
    expect(labelInput.value).toBe("用户名");

    fireEvent.click(within(dialog).getByRole("button", { name: "添加配置项" }));
    const configKey = within(dialog).getByLabelText(
      "配置键"
    ) as HTMLInputElement;
    configKey.focus();
    fireEvent.input(configKey, { target: { value: "baseUrl" } });
    expect(within(dialog).getByLabelText("配置键")).toBe(configKey);
    expect(document.activeElement).toBe(configKey);
    fireEvent.input(configKey, { target: { value: "baseUrl2" } });
    expect(configKey.value).toBe("baseUrl2");
    expect(within(dialog).getByLabelText("配置键")).toBe(configKey);
  });

  it("filters provider cards by name or id", async () => {
    stubFetch(
      routes(
        [
          makeProvider(),
          makeProvider({ id: "relay", name: "我的中转", isBuiltin: false }),
          makeProvider({ id: "deepseek", name: "DeepSeek" }),
        ],
        [{ name: "某中转站", count: 2 }]
      )
    );
    render(() => <ProvidersPage />);
    await waitFor(() => expect(screen.getByText("Anthropic")).toBeTruthy());

    const filter = screen.getByLabelText("筛选提供商") as HTMLInputElement;
    expect(filter.type).toBe("search");
    fireEvent.input(filter, { target: { value: "中转" } });
    expect(screen.getByText("我的中转")).toBeTruthy();
    expect(screen.queryByText("Anthropic")).toBeNull();
    expect(screen.queryByText("DeepSeek")).toBeNull();
    // Unregistered names stay in their own section while the registry filters.
    expect(screen.getByText("某中转站")).toBeTruthy();
    expect(screen.getByText("1 / 3")).toBeTruthy();

    fireEvent.input(filter, { target: { value: "DEEP" } });
    expect(screen.getByText("DeepSeek")).toBeTruthy();
    expect(screen.queryByText("我的中转")).toBeNull();

    fireEvent.input(filter, { target: { value: "missing" } });
    expect(screen.getByText("没有匹配的提供商。")).toBeTruthy();
    expect(screen.queryByText("Anthropic")).toBeNull();

    fireEvent.input(filter, { target: { value: "" } });
    expect(screen.getByText("Anthropic")).toBeTruthy();
    expect(screen.getByText("我的中转")).toBeTruthy();
    expect(screen.queryByText("没有匹配的提供商。")).toBeNull();
  });

  it("toggles the mobile 更多 menu and closes it after an action", async () => {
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

    const card = cardFor("Anthropic");
    const more = within(card).getByRole("button", { name: "更多" });
    const panel = card.querySelector(".provider-actions-panel") as HTMLElement;
    expect(more.getAttribute("aria-expanded")).toBe("false");
    expect(panel.classList.contains("provider-actions-panel-open")).toBe(false);

    fireEvent.click(more);
    expect(more.getAttribute("aria-expanded")).toBe("true");
    expect(panel.classList.contains("provider-actions-panel-open")).toBe(true);

    fireEvent.keyDown(more.parentElement as HTMLElement, { key: "Escape" });
    expect(more.getAttribute("aria-expanded")).toBe("false");
    expect(panel.classList.contains("provider-actions-panel-open")).toBe(false);

    vi.spyOn(window, "confirm").mockReturnValue(false);
    fireEvent.click(more);
    fireEvent.click(within(card).getByRole("button", { name: "删除" }));
    expect(more.getAttribute("aria-expanded")).toBe("false");
    expect(panel.classList.contains("provider-actions-panel-open")).toBe(false);

    fireEvent.click(more);
    fireEvent.click(within(card).getByRole("button", { name: "停用" }));
    await waitFor(() =>
      expect(
        within(cardFor("Anthropic")).getByRole("button", { name: "启用" })
      ).toBeTruthy()
    );
    expect(
      within(cardFor("Anthropic"))
        .getByRole("button", { name: "更多" })
        .getAttribute("aria-expanded")
    ).toBe("false");
  });

  it("toggles provider card details from the 详情 button", async () => {
    stubFetch(
      routes([
        makeProvider({
          credentialFields: [
            { key: "apiKey", label: "API Key", type: "password" },
          ],
          plans: [{ id: "pro", name: "Pro 方案" }],
        }),
      ])
    );
    render(() => <ProvidersPage />);
    await waitFor(() => expect(screen.getByText("Anthropic")).toBeTruthy());

    const card = cardFor("Anthropic");
    const toggle = within(card).getByRole("button", { name: "详情" });
    const details = card.querySelector(".provider-card-details") as HTMLElement;
    expect(toggle.getAttribute("aria-expanded")).toBe("false");
    expect(toggle.getAttribute("aria-controls")).toBe(details.id);
    expect(details.classList.contains("provider-card-details-open")).toBe(
      false
    );

    fireEvent.click(toggle);
    expect(toggle.getAttribute("aria-expanded")).toBe("true");
    expect(toggle.textContent).toBe("收起");
    expect(details.classList.contains("provider-card-details-open")).toBe(true);

    fireEvent.click(toggle);
    expect(toggle.getAttribute("aria-expanded")).toBe("false");
    expect(toggle.textContent).toBe("详情");
    expect(details.classList.contains("provider-card-details-open")).toBe(
      false
    );
  });

  it("collapses advanced provider settings and opens them when validation fails", async () => {
    stubFetch(routes([makeProvider()]));
    render(() => <ProvidersPage />);
    await waitFor(() => expect(screen.getByText("Anthropic")).toBeTruthy());
    fireEvent.click(screen.getByRole("button", { name: "新建提供商" }));
    const dialog = screen.getByRole("dialog") as HTMLElement;

    const toggle = within(dialog).getByRole("button", { name: /高级设置/ });
    expect(toggle.getAttribute("aria-expanded")).toBe("false");
    const advancedFields = Array.from(
      dialog.querySelectorAll(".provider-advanced-field")
    );
    expect(advancedFields.length).toBeGreaterThan(0);
    expect(
      advancedFields.every((field) =>
        field.classList.contains("provider-section-collapsed")
      )
    ).toBe(true);

    fireEvent.click(toggle);
    expect(toggle.getAttribute("aria-expanded")).toBe("true");
    expect(
      advancedFields.every(
        (field) => !field.classList.contains("provider-section-collapsed")
      )
    ).toBe(true);
    const timeoutInput = within(dialog).getByLabelText(
      "脚本超时（秒）"
    ) as HTMLInputElement;
    fireEvent.input(timeoutInput, { target: { value: "15" } });
    fireEvent.click(toggle);
    expect(toggle.getAttribute("aria-expanded")).toBe("false");
    expect(
      advancedFields.every((field) =>
        field.classList.contains("provider-section-collapsed")
      )
    ).toBe(true);
    // Collapsing must keep entered values.
    expect(timeoutInput.value).toBe("15");

    fireEvent.input(within(dialog).getByLabelText("ID *"), {
      target: { value: "my-relay" },
    });
    fireEvent.input(within(dialog).getByLabelText("名称 *"), {
      target: { value: "我的中转" },
    });
    fireEvent.input(timeoutInput, { target: { value: "0" } });
    fireEvent.submit(dialogForm());

    await waitFor(() =>
      expect(within(dialog).getByRole("alert").textContent).toContain(
        "脚本超时必须为正整数"
      )
    );
    // The error's section springs open so the invalid field is reachable.
    expect(toggle.getAttribute("aria-expanded")).toBe("true");
    expect(
      advancedFields.every(
        (field) => !field.classList.contains("provider-section-collapsed")
      )
    ).toBe(true);
  });

  it("dry-runs an unsaved script from the create dialog", async () => {
    const scriptText =
      "(http, kind, subscription, provider) => ({ weekly: null })";
    let dryRunBody: Record<string, unknown> | null = null;
    stubFetch({
      ...routes([makeProvider()]),
      "POST /api/providers/script/dry-run": (init) => {
        dryRunBody = JSON.parse(String(init?.body));
        return {
          body: {
            result: {
              provider: "my-relay",
              fiveHour: {
                limit: "10",
                used: "2",
                remaining: "8",
                resetTime: null,
              },
              weekly: null,
              monthly: null,
            },
            error: null,
            logs: ["保存前试运行"],
          },
        };
      },
    });

    render(() => <ProvidersPage />);
    await waitFor(() => expect(screen.getByText("Anthropic")).toBeTruthy());
    fireEvent.click(screen.getByRole("button", { name: "新建提供商" }));
    const dialog = screen.getByRole("dialog") as HTMLElement;
    fireEvent.input(within(dialog).getByLabelText("ID *"), {
      target: { value: "my-relay" },
    });
    fireEvent.input(within(dialog).getByLabelText("名称 *"), {
      target: { value: "我的中转" },
    });
    fireEvent.input(within(dialog).getByLabelText("网站"), {
      target: { value: "https://relay.example.com" },
    });
    fireEvent.input(within(dialog).getByLabelText("脚本"), {
      target: { value: scriptText },
    });
    fireEvent.click(within(dialog).getByRole("button", { name: "添加配置项" }));
    fireEvent.input(within(dialog).getByLabelText("配置键"), {
      target: { value: "baseUrl" },
    });
    fireEvent.input(within(dialog).getByLabelText("配置值"), {
      target: { value: "https://api.example.com" },
    });
    fireEvent.input(within(dialog).getByLabelText("脚本超时（秒）"), {
      target: { value: "15" },
    });
    fireEvent.input(within(dialog).getByLabelText("脚本内存上限（MiB）"), {
      target: { value: "48" },
    });
    fireEvent.click(
      within(dialog).getByRole("button", { name: "添加凭据字段" })
    );
    fireEvent.input(within(dialog).getByLabelText("字段键"), {
      target: { value: "token" },
    });
    fireEvent.input(within(dialog).getByLabelText("字段标签"), {
      target: { value: "Token" },
    });
    fireEvent.change(within(dialog).getByLabelText("字段类型"), {
      target: { value: "password" },
    });
    fireEvent.input(within(dialog).getByLabelText("试运行凭据 Token"), {
      target: { value: "temp-token" },
    });
    fireEvent.click(within(dialog).getByRole("button", { name: "试运行" }));

    await waitFor(() =>
      expect(within(dialog).getByText(/保存前试运行/)).toBeTruthy()
    );
    expect(within(dialog).getByText(/"remaining": "8"/)).toBeTruthy();
    expect(dryRunBody).toEqual({
      kind: "usage",
      credentials: { token: "temp-token" },
      script: scriptText,
      config: { baseUrl: "https://api.example.com" },
      scriptTimeoutSeconds: 15,
      scriptMemoryMiB: 48,
      provider: {
        id: "my-relay",
        name: "我的中转",
        website: "https://relay.example.com",
      },
    });
  });

  it("dry-runs the script with temporary credentials and shows result and logs", async () => {
    const relayScript =
      "(http, kind, subscription, provider) => ({ weekly: null })";
    const relay = makeProvider({
      id: "relay",
      name: "我的中转",
      isBuiltin: false,
      script: relayScript,
      config: { baseUrl: "https://relay.example.com" },
      credentialFields: [
        { key: "token", label: "Token", type: "password", required: true },
      ],
      capabilities: {
        usage: { supported: true, adapter: "script" },
        balance: { supported: true, adapter: "script" },
        models: { supported: false },
      },
    });
    let dryRunBody: Record<string, unknown> | null = null;
    stubFetch({
      ...routes([relay]),
      "POST /api/providers/relay/script/dry-run": (init) => {
        dryRunBody = JSON.parse(String(init?.body));
        return {
          body: {
            result: {
              provider: "relay",
              fiveHour: {
                limit: "10",
                used: "2",
                remaining: "8",
                resetTime: null,
              },
              weekly: null,
              monthly: null,
            },
            error: null,
            logs: ["登录成功", "取数成功"],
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
    fireEvent.input(within(dialog).getByLabelText("试运行凭据 Token"), {
      target: { value: "temp-token" },
    });
    fireEvent.change(within(dialog).getByLabelText("查询类型"), {
      target: { value: "balance" },
    });
    fireEvent.click(within(dialog).getByRole("button", { name: "试运行" }));

    await waitFor(() =>
      expect(within(dialog).getByText(/登录成功/)).toBeTruthy()
    );
    expect(within(dialog).getByText(/取数成功/)).toBeTruthy();
    expect(within(dialog).getByText(/"remaining": "8"/)).toBeTruthy();
    expect(dryRunBody).toEqual({
      kind: "balance",
      credentials: { token: "temp-token" },
      script: relayScript,
      config: { baseUrl: "https://relay.example.com" },
    });
  });

  it("shows dry-run errors and script logs inline", async () => {
    const relay = makeProvider({
      id: "relay",
      name: "我的中转",
      isBuiltin: false,
      script: "() => ({})",
      config: {},
      credentialFields: [],
      capabilities: {
        usage: { supported: true, adapter: "script" },
        balance: { supported: false },
        models: { supported: false },
      },
    });
    stubFetch({
      ...routes([relay]),
      "POST /api/providers/relay/script/dry-run": {
        body: {
          result: null,
          error: 'usage result field "fiveHour.limit": is required',
          logs: ["失败前日志"],
        },
      },
    });

    render(() => <ProvidersPage />);
    await waitFor(() => expect(screen.getByText("我的中转")).toBeTruthy());
    fireEvent.click(
      within(cardFor("我的中转")).getByRole("button", { name: "编辑" })
    );
    const dialog = screen.getByRole("dialog") as HTMLElement;
    fireEvent.click(within(dialog).getByRole("button", { name: "试运行" }));

    await waitFor(() =>
      expect(within(dialog).getByRole("alert").textContent).toContain(
        "fiveHour.limit"
      )
    );
    expect(within(dialog).getByText(/失败前日志/)).toBeTruthy();
  });

  it("clears dry-run result and logs when the script changes after a successful run", async () => {
    stubFetch({
      ...routes([makeProvider()]),
      "POST /api/providers/script/dry-run": {
        body: {
          result: { provider: "my-relay", weekly: null },
          error: null,
          logs: ["旧运行日志"],
        },
      },
    });

    render(() => <ProvidersPage />);
    await waitFor(() => expect(screen.getByText("Anthropic")).toBeTruthy());
    fireEvent.click(screen.getByRole("button", { name: "新建提供商" }));
    const dialog = screen.getByRole("dialog") as HTMLElement;
    fireEvent.input(within(dialog).getByLabelText("ID *"), {
      target: { value: "my-relay" },
    });
    fireEvent.input(within(dialog).getByLabelText("名称 *"), {
      target: { value: "我的中转" },
    });
    fireEvent.input(within(dialog).getByLabelText("脚本"), {
      target: { value: "() => ({ weekly: null })" },
    });
    fireEvent.click(
      within(dialog).getByRole("button", { name: "添加凭据字段" })
    );
    fireEvent.input(within(dialog).getByLabelText("字段键"), {
      target: { value: "token" },
    });
    fireEvent.input(within(dialog).getByLabelText("试运行凭据 token"), {
      target: { value: "temp-token" },
    });
    fireEvent.click(within(dialog).getByRole("button", { name: "试运行" }));

    await waitFor(() =>
      expect(within(dialog).getByText(/旧运行日志/)).toBeTruthy()
    );
    expect(within(dialog).getByText("返回结果")).toBeTruthy();

    fireEvent.input(within(dialog).getByLabelText("脚本"), {
      target: { value: "() => { syntax error" },
    });

    await waitFor(() =>
      expect(within(dialog).queryByText(/旧运行日志/)).toBeNull()
    );
    expect(within(dialog).queryByText("返回结果")).toBeNull();
    expect(within(dialog).getByText("无脚本输出")).toBeTruthy();
  });

  it("clears dry-run output when saving is rejected", async () => {
    stubFetch({
      ...routes([makeProvider()]),
      "POST /api/providers/script/dry-run": {
        body: {
          result: { provider: "my-relay", weekly: null },
          error: null,
          logs: ["试运行日志"],
        },
      },
      "POST /api/providers": {
        status: 400,
        body: { error: "Provider script exceeds maximum length: 70000" },
      },
    });

    render(() => <ProvidersPage />);
    await waitFor(() => expect(screen.getByText("Anthropic")).toBeTruthy());
    fireEvent.click(screen.getByRole("button", { name: "新建提供商" }));
    const dialog = screen.getByRole("dialog") as HTMLElement;
    fireEvent.input(within(dialog).getByLabelText("ID *"), {
      target: { value: "my-relay" },
    });
    fireEvent.input(within(dialog).getByLabelText("名称 *"), {
      target: { value: "我的中转" },
    });
    fireEvent.input(within(dialog).getByLabelText("脚本"), {
      target: { value: "() => ({ weekly: null })" },
    });
    fireEvent.click(within(dialog).getByRole("button", { name: "试运行" }));

    await waitFor(() =>
      expect(within(dialog).getByText(/试运行日志/)).toBeTruthy()
    );
    expect(within(dialog).getByText("返回结果")).toBeTruthy();

    fireEvent.submit(dialogForm());

    await waitFor(() =>
      expect(within(dialog).getByRole("alert").textContent).toContain(
        "exceeds maximum length"
      )
    );
    expect(within(dialog).queryByText(/试运行日志/)).toBeNull();
    expect(within(dialog).queryByText("返回结果")).toBeNull();
  });

  it("shows only the latest output after a failed run is followed by a successful one", async () => {
    const relay = makeProvider({
      id: "relay",
      name: "我的中转",
      isBuiltin: false,
      script: "() => ({})",
      config: {},
      credentialFields: [],
      capabilities: {
        usage: { supported: true, adapter: "script" },
        balance: { supported: false, adapter: "" },
        models: { supported: false },
      },
    });
    let calls = 0;
    stubFetch({
      ...routes([relay]),
      "POST /api/providers/relay/script/dry-run": () => {
        calls += 1;
        if (calls === 1) {
          return {
            body: {
              result: null,
              error: 'usage result field "fiveHour.limit": is required',
              logs: ["第一次日志"],
            },
          };
        }
        return {
          body: {
            result: { provider: "relay", weekly: null },
            error: null,
            logs: ["第二次日志"],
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
    fireEvent.click(within(dialog).getByRole("button", { name: "试运行" }));

    await waitFor(() =>
      expect(within(dialog).getByRole("alert").textContent).toContain(
        "fiveHour.limit"
      )
    );
    expect(within(dialog).getByText(/第一次日志/)).toBeTruthy();

    fireEvent.click(within(dialog).getByRole("button", { name: "试运行" }));

    await waitFor(() =>
      expect(within(dialog).getByText(/第二次日志/)).toBeTruthy()
    );
    expect(within(dialog).getByText("返回结果")).toBeTruthy();
    expect(within(dialog).getByText(/"weekly": null/)).toBeTruthy();
    expect(within(dialog).queryByText(/第一次日志/)).toBeNull();
    expect(within(dialog).queryByText(/fiveHour.limit/)).toBeNull();
  });

  it("clears dry-run output when config, query kind or temporary credentials change in the edit dialog", async () => {
    const relay = makeProvider({
      id: "relay",
      name: "我的中转",
      isBuiltin: false,
      script: "() => ({})",
      config: { baseUrl: "https://relay.example.com" },
      credentialFields: [
        { key: "token", label: "Token", type: "password", required: true },
      ],
      capabilities: {
        usage: { supported: true, adapter: "script" },
        balance: { supported: true, adapter: "script" },
        models: { supported: false },
      },
    });
    let calls = 0;
    stubFetch({
      ...routes([relay]),
      "POST /api/providers/relay/script/dry-run": () => {
        calls += 1;
        return {
          body: {
            result: { provider: "relay", run: calls },
            error: null,
            logs: [`第${calls}次日志`],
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
    fireEvent.input(within(dialog).getByLabelText("试运行凭据 Token"), {
      target: { value: "temp-token" },
    });

    const runAndExpect = async (runNumber: number) => {
      fireEvent.click(within(dialog).getByRole("button", { name: "试运行" }));
      await waitFor(() =>
        expect(
          within(dialog).getByText(new RegExp(`第${runNumber}次日志`))
        ).toBeTruthy()
      );
      expect(within(dialog).getByText("返回结果")).toBeTruthy();
    };

    await runAndExpect(1);
    fireEvent.input(within(dialog).getByLabelText("配置值"), {
      target: { value: "https://changed.example.com" },
    });
    await waitFor(() =>
      expect(within(dialog).queryByText(/第1次日志/)).toBeNull()
    );
    expect(within(dialog).queryByText("返回结果")).toBeNull();

    await runAndExpect(2);
    fireEvent.change(within(dialog).getByLabelText("查询类型"), {
      target: { value: "balance" },
    });
    await waitFor(() =>
      expect(within(dialog).queryByText(/第2次日志/)).toBeNull()
    );
    expect(within(dialog).queryByText("返回结果")).toBeNull();

    await runAndExpect(3);
    fireEvent.input(within(dialog).getByLabelText("试运行凭据 Token"), {
      target: { value: "another-token" },
    });
    await waitFor(() =>
      expect(within(dialog).queryByText(/第3次日志/)).toBeNull()
    );
    expect(within(dialog).queryByText("返回结果")).toBeNull();
  });

  it("shows a running state while dry-run is pending and discards stale output after edits", async () => {
    const relay = makeProvider({
      id: "relay",
      name: "我的中转",
      isBuiltin: false,
      script: "() => ({})",
      config: {},
      credentialFields: [],
      capabilities: {
        usage: { supported: true, adapter: "script" },
        balance: { supported: false, adapter: "" },
        models: { supported: false },
      },
    });
    let resolveDryRun: ((reply: { body: unknown }) => void) | undefined;
    stubFetch({
      ...routes([relay]),
      "POST /api/providers/relay/script/dry-run": () =>
        new Promise((resolve) => {
          resolveDryRun = resolve;
        }),
    });

    render(() => <ProvidersPage />);
    await waitFor(() => expect(screen.getByText("我的中转")).toBeTruthy());
    fireEvent.click(
      within(cardFor("我的中转")).getByRole("button", { name: "编辑" })
    );
    const dialog = screen.getByRole("dialog") as HTMLElement;
    fireEvent.click(within(dialog).getByRole("button", { name: "试运行" }));

    const runningButton = within(dialog).getByRole("button", {
      name: "试运行中...",
    }) as HTMLButtonElement;
    expect(runningButton.disabled).toBe(true);

    fireEvent.input(within(dialog).getByLabelText("脚本"), {
      target: { value: "() => ({ changed: true })" },
    });
    await waitFor(() =>
      expect(
        within(dialog).getByRole("button", { name: "试运行" })
      ).toBeTruthy()
    );

    resolveDryRun!({
      body: {
        result: { provider: "relay", stale: true },
        error: null,
        logs: ["过期日志"],
      },
    });
    await new Promise((resolve) => setTimeout(resolve, 0));

    expect(within(dialog).queryByText(/过期日志/)).toBeNull();
    expect(within(dialog).queryByText("返回结果")).toBeNull();
  });
});
