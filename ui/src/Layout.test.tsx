import { cleanup, fireEvent, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { activeNavItem, navItems } from "./Layout";
import { routes } from "./routes";
import { renderAt } from "./testing/routeContract";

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
});

describe("Layout", () => {
  afterEach(cleanup);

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

  it("links the product name to the overview", async () => {
    renderAt(routes, "/traces");
    expect((await screen.findByRole("link", { name: "kaidoku-dev" })).getAttribute("href")).toBe("/");
  });

  it("follows the OS by default and switches the colors of the screen to the chosen one", async () => {
    localStorage.clear();
    renderAt(routes, "/traces");
    const scheme = () => document.documentElement.getAttribute("data-mantine-color-scheme");
    const control = await screen.findByRole("radiogroup", { name: "画面の色" });
    expect(within(control).getByRole("radio", { name: "OS に合わせる" })).toHaveProperty("checked", true);
    // テストの OS の設定は明るい色（matchMedia の代わりは、どの条件にも当たらない）。
    expect(scheme()).toBe("light");
    fireEvent.click(within(control).getByRole("radio", { name: "暗い" }));
    expect(scheme()).toBe("dark");
    fireEvent.click(within(control).getByRole("radio", { name: "明るい" }));
    expect(scheme()).toBe("light");
    localStorage.clear();
  });
});
