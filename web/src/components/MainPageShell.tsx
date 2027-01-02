import {
  createEffect,
  createSignal,
  For,
  onCleanup,
  onMount,
  Show,
  type Component,
  type JSX,
} from "solid-js";
import { ThemeToggle } from "./ThemeToggle";

export type MainPage =
  | "subscriptions"
  | "tools"
  | "proxy-subscriptions"
  | "providers"
  | "notifications";

export interface MainPageShellProps {
  activePage: MainPage;
  children: JSX.Element;
}

const mainPages: Array<{ id: MainPage; href: string; label: string }> = [
  { id: "subscriptions", href: "/subscriptions", label: "订阅" },
  { id: "tools", href: "/tools", label: "工具" },
  {
    id: "proxy-subscriptions",
    href: "/proxy-subscriptions",
    label: "代理订阅",
  },
  { id: "notifications", href: "/notifications", label: "通知" },
];

/**
 * MainPageShell is the shared chrome for the three main pages, ported from
 * components/MainPageShell.tsx: title, the main nav (aria-current on the
 * active page), theme toggle and the change-password shortcut.
 */
export const MainPageShell: Component<MainPageShellProps> = (props) => {
  const [isPhone, setIsPhone] = createSignal(false);
  const [moreOpen, setMoreOpen] = createSignal(false);
  let moreMenu: HTMLDivElement | undefined;
  let moreTrigger: HTMLButtonElement | undefined;
  let providersLink: HTMLAnchorElement | undefined;

  onMount(() => {
    if (typeof window.matchMedia !== "function") return;
    const query = window.matchMedia("(max-width: 720px)");
    const update = () => {
      setIsPhone(query.matches);
      if (!query.matches) setMoreOpen(false);
    };
    update();
    query.addEventListener?.("change", update);
    onCleanup(() => query.removeEventListener?.("change", update));
  });

  createEffect(() => {
    if (!moreOpen() || !isPhone()) return;
    providersLink?.focus();
    const dismissKey = (event: KeyboardEvent) => {
      if (event.key !== "Escape") return;
      event.preventDefault();
      moreTrigger?.focus();
      setMoreOpen(false);
    };
    const dismissOutside = (event: PointerEvent) => {
      if (event.target instanceof Node && !moreMenu?.contains(event.target)) {
        setMoreOpen(false);
      }
    };
    document.addEventListener("keydown", dismissKey);
    document.addEventListener("pointerdown", dismissOutside);
    onCleanup(() => {
      document.removeEventListener("keydown", dismissKey);
      document.removeEventListener("pointerdown", dismissOutside);
    });
  });

  return (
    <div class="main-shell">
      <a class="skip-link" href="#main-content">
        跳到主内容
      </a>
      <header class="main-shell-header">
        <p class="main-shell-title">AI订阅管理</p>
        <div class="main-shell-actions">
          <nav aria-label="主要页面" class="main-shell-nav">
            <For each={mainPages}>
              {(page) => (
                <a
                  href={page.href}
                  classList={{ active: props.activePage === page.id }}
                  aria-current={
                    props.activePage === page.id ? "page" : undefined
                  }
                >
                  {page.label}
                </a>
              )}
            </For>
          </nav>
          <Show
            when={isPhone()}
            fallback={
              <>
                <ThemeToggle />
                <a
                  href="/providers"
                  class="main-shell-icon-link"
                  title="提供商管理"
                  aria-label="提供商管理"
                >
                  提供商
                </a>
                <a
                  href="/change-password"
                  class="main-shell-icon-link"
                  title="修改密码"
                  aria-label="修改密码"
                >
                  设置
                </a>
              </>
            }
          >
            <div class="main-shell-more" ref={moreMenu}>
              <button
                ref={moreTrigger}
                type="button"
                class="main-shell-more-trigger"
                aria-label="更多设置"
                aria-expanded={moreOpen()}
                aria-controls="main-shell-settings-menu"
                onClick={() => setMoreOpen((open) => !open)}
              >
                更多
              </button>
              <Show when={moreOpen()}>
                <div
                  id="main-shell-settings-menu"
                  class="main-shell-more-panel"
                  aria-label="更多设置"
                >
                  <a
                    ref={providersLink}
                    href="/providers"
                    aria-current={
                      props.activePage === "providers" ? "page" : undefined
                    }
                  >
                    提供商管理
                  </a>
                  <a href="/change-password">修改密码</a>
                  <ThemeToggle showLabel />
                </div>
              </Show>
            </div>
          </Show>
        </div>
      </header>
      <div class="main-shell-content" id="main-content">
        {props.children}
      </div>
    </div>
  );
};
