import { cleanup, screen, within } from "@testing-library/react";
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

  it("links the product name to the overview", async () => {
    renderAt(routes, "/traces");
    expect((await screen.findByRole("link", { name: "kaidoku-dev" })).getAttribute("href")).toBe("/");
  });
});
