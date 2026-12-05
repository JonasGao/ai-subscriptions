import { cleanup, render } from "@solidjs/testing-library";
import { afterEach, expect, it, vi } from "vitest";
import { ProxySubscriptionsPage } from "./ProxySubscriptionsPage";

vi.mock("../components/MainPageShell", () => ({
  MainPageShell: (props: { children: unknown }) => props.children,
}));

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

it("refreshes the open ledger at Beijing midnight", async () => {
  vi.useFakeTimers();
  const midnight = Date.parse("2026-12-06T00:00:00+08:00");
  vi.setSystemTime(midnight - 1000);
  const subscription = {
    id: "relay",
    name: "Relay",
    monthlyPrice: 12,
    expirationDate: "2026-12-05",
    createdAt: "2026-12-01T00:00:00Z",
    updatedAt: "2026-12-01T00:00:00Z",
  };
  const fetch = vi.fn(async (path: string) =>
    Response.json(
      path === "/api/proxy-subscriptions"
        ? [
            {
              ...subscription,
              status: Date.now() >= midnight ? "expired" : "in-use",
            },
          ]
        : []
    )
  );
  vi.stubGlobal("fetch", fetch);
  const { container } = render(() => <ProxySubscriptionsPage />);
  const status = () => container.querySelector(".proxy-status")?.textContent;

  await vi.advanceTimersByTimeAsync(0);
  expect(status()).toBe("正在使用");
  await vi.advanceTimersByTimeAsync(999);
  expect(status()).toBe("正在使用");
  await vi.advanceTimersByTimeAsync(1);
  expect(status()).toBe("已过期");

  cleanup();
  const requestCount = fetch.mock.calls.length;
  await vi.advanceTimersByTimeAsync(24 * 60 * 60 * 1000);
  expect(fetch).toHaveBeenCalledTimes(requestCount);
});
