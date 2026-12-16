import { cleanup, fireEvent, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { activeNavItem, navItems } from "./Layout";
import { routes } from "./routes";
import { renderAt } from "./testing/routeContract";
import { navCollapsedKey } from "./ui/navCollapse";
import { toneById, toneKey } from "./ui/tones";

describe("activeNavItem", () => {
  it("picks the item whose page or its descendants is open", () => {
    expect(activeNavItem("/traces")).toBe("/traces");
    expect(activeNavItem("/traces/t1/steps/s1")).toBe("/traces");
    expect(activeNavItem("/snapshots/captures/c1")).toBe("/snapshots");
  });

  it("picks the overview for pages that no other item covers", () => {
    expect(activeNavItem("/")).toBe("/");
    expect(activeNavItem("/components/etcd/settings")).toBe("/");
    expect(activeNavItem("/tracesx")).toBe("/");
  });

  it("selects no item on the developer pages", () => {
    expect(activeNavItem("/dev/components")).toBeUndefined();
    expect(activeNavItem("/dev")).toBeUndefined();
    expect(activeNavItem("/devices")).toBe("/");
  });
});

describe("Layout", () => {
  afterEach(() => {
    cleanup();
    localStorage.removeItem(navCollapsedKey);
  });

  it("lists every page in the navigation and marks the open one", async () => {
    renderAt(routes, "/traces");
    const nav = await screen.findByRole("navigation", { name: "ページ" });
    for (const item of navItems) {
      expect(within(nav).getByRole("link", { name: item.label })).toBeTruthy();
    }
    expect(within(nav).getByRole("link", { name: "トレース" }).getAttribute("aria-current")).toBe("page");
    expect(within(nav).getByRole("link", { name: "全体図" }).getAttribute("aria-current")).toBeNull();
  });

  it("shows the current goal under its outer goals, which link back to their pages", async () => {
    renderAt(routes, "/components/etcd/logs");
    const goals = await screen.findByRole("navigation", { name: "ゴール" });
    expect(within(goals).getByRole("link", { name: "etcd を調べる" }).getAttribute("href")).toBe("/components/etcd");
    expect(goals.querySelector('[aria-current="page"]')?.textContent).toBe("ログを読む");
    expect(goals.textContent).not.toContain("クラスタの様子を見る");
  });

  it("collapses the navigation to icons and expands it again, keeping the name of every link", async () => {
    localStorage.clear();
    renderAt(routes, "/traces");
    const nav = await screen.findByRole("navigation", { name: "ページ" });
    const collapse = screen.getByRole("button", { name: "メニューを畳む" });
    expect(collapse.getAttribute("aria-expanded")).toBe("true");
    expect(nav.textContent).toContain("トレース");

    fireEvent.click(collapse);
    const expand = screen.getByRole("button", { name: "メニューを広げる" });
    expect(expand.getAttribute("aria-expanded")).toBe("false");
    expect(localStorage.getItem(navCollapsedKey)).toBe("true");
    // ラベルの文字は出さず、名前（aria-label）とマウスを重ねたときの説明（title）で同じラベルを持つ。
    for (const item of navItems) {
      expect(nav.textContent).not.toContain(item.label);
      const link = within(nav).getByRole("link", { name: item.label });
      expect(link.getAttribute("title")).toBe(item.label);
    }
    expect(within(nav).getByRole("link", { name: "トレース" }).getAttribute("aria-current")).toBe("page");

    fireEvent.click(expand);
    expect(screen.getByRole("button", { name: "メニューを畳む" }).getAttribute("aria-expanded")).toBe("true");
    expect(localStorage.getItem(navCollapsedKey)).toBe("false");
    for (const item of navItems) {
      expect(within(nav).getByRole("link", { name: item.label }).textContent).toBe(item.label);
    }
    localStorage.clear();
  });

  it("opens with the navigation collapsed when it was collapsed last time", async () => {
    localStorage.clear();
    localStorage.setItem(navCollapsedKey, "true");
    renderAt(routes, "/");
    const nav = await screen.findByRole("navigation", { name: "ページ" });
    expect(screen.getByRole("button", { name: "メニューを広げる" }).getAttribute("aria-expanded")).toBe("false");
    expect(within(nav).getByRole("link", { name: "全体図" }).textContent).toBe("");
    localStorage.clear();
  });

  it("moves the menu width with the motion token", async () => {
    renderAt(routes, "/traces");
    await screen.findByRole("navigation", { name: "ページ" });
    const shell = document.querySelector<HTMLElement>(".mantine-AppShell-root");
    expect(shell?.style.getPropertyValue("--app-shell-transition-duration")).toBe("var(--kd-motion-transition)");
  });

  it("links the product name to the overview", async () => {
    renderAt(routes, "/traces");
    expect((await screen.findByRole("link", { name: "kaidoku-dev" })).getAttribute("href")).toBe("/");
  });

  it("shows the dark colors by default and switches the colors of the screen to the chosen one", async () => {
    localStorage.clear();
    renderAt(routes, "/traces");
    const scheme = () => document.documentElement.getAttribute("data-mantine-color-scheme");
    const control = await screen.findByRole("radiogroup", { name: "画面の色" });
    expect(within(control).getByRole("radio", { name: "暗い" })).toHaveProperty("checked", true);
    expect(scheme()).toBe("dark");
    fireEvent.click(within(control).getByRole("radio", { name: "明るい" }));
    expect(scheme()).toBe("light");
    // OS に合わせるときは、テストの OS の設定の明るい色になる（matchMedia の代わりは、どの条件にも当たらない）。
    fireEvent.click(within(control).getByRole("radio", { name: "暗い" }));
    expect(scheme()).toBe("dark");
    fireEvent.click(within(control).getByRole("radio", { name: "OS に合わせる" }));
    expect(scheme()).toBe("light");
    localStorage.clear();
  });

  it("switches the tone of the grays and keeps it in the browser", async () => {
    localStorage.clear();
    renderAt(routes, "/traces");
    const body = () => getComputedStyle(document.documentElement).getPropertyValue("--mantine-color-body").trim();
    const select = await screen.findByRole("combobox", { name: "色調" });
    expect(within(select).getByRole("option", { name: "青みの灰色" })).toHaveProperty("selected", true);
    expect(body()).toBe(toneById("blueGray").tokens.surface.dark.app);
    fireEvent.change(select, { target: { value: "warmGray" } });
    expect(body()).toBe(toneById("warmGray").tokens.surface.dark.app);
    expect(localStorage.getItem(toneKey)).toBe("warmGray");
    localStorage.clear();
  });
});
