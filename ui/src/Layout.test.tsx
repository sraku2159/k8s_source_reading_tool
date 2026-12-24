import { cleanup, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { navItems } from "./navMenu";
import { routes } from "./routes";
import { renderAt } from "./testing/routeContract";
import { navCollapsedKey } from "./ui/navCollapse";
import { toneById, toneKey } from "./ui/tones";

describe("Layout", () => {
  afterEach(() => {
    cleanup();
    vi.restoreAllMocks();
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

  it("moves the controls of the look into the menu on a narrow screen, where they do not fit in the header", async () => {
    const matchMedia = window.matchMedia;
    vi.spyOn(window, "matchMedia").mockImplementation((query) => ({
      ...matchMedia(query),
      matches: query.includes("max-width"),
    }));
    renderAt(routes, "/traces");
    const header = await screen.findByRole("banner");
    expect(within(header).getByRole("button", { name: "操作の一覧を開く" })).toBeTruthy();
    expect(within(header).queryByRole("combobox", { name: "色調" })).toBeNull();
    const look = within(screen.getByRole("navigation", { name: "ページ" })).getByRole("region", {
      name: "画面の見た目",
    });
    expect(within(look).getByRole("combobox", { name: "色調" })).toBeTruthy();
    expect(within(look).getByRole("radiogroup", { name: "画面の色" })).toBeTruthy();
  });

  it("groups the menu into the goal and the cluster", async () => {
    renderAt(routes, "/traces");
    const nav = await screen.findByRole("navigation", { name: "ページ" });
    const goal = within(nav).getByRole("group", { name: "ゴール" });
    const cluster = within(nav).getByRole("group", { name: "クラスタ" });
    expect(within(goal).getByRole("link", { name: "トレース" })).toBeTruthy();
    expect(within(goal).getByRole("link", { name: "データの送信" })).toBeTruthy();
    expect(within(cluster).getByRole("link", { name: "全体図" })).toBeTruthy();
    expect(within(nav).queryByRole("link", { name: /に戻る$/ })).toBeNull();
  });

  it("goes back in one click from a cluster page to the goal that was open", async () => {
    const { router } = renderAt(routes, "/traces/t1/read/s1?panel=values");
    const nav = await screen.findByRole("navigation", { name: "ページ" });
    fireEvent.click(within(nav).getByRole("link", { name: "全体図" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/"));
    const back = await within(nav).findByRole("link", { name: "「ID s1 のステップを読む」に戻る" });
    expect(back.getAttribute("href")).toBe("/traces/t1/read/s1?panel=values");
    expect(back.textContent).toContain("ゴールに戻る");
    fireEvent.click(back);
    await waitFor(() => expect(router.state.location.pathname).toBe("/traces/t1/read/s1"));
    expect(within(nav).queryByRole("link", { name: /に戻る$/ })).toBeNull();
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

  it("opens the command list with Ctrl+K, narrows it by typing and runs the chosen command", async () => {
    localStorage.clear();
    const { router } = renderAt(routes, "/traces");
    await screen.findByRole("navigation", { name: "ページ" });
    fireEvent.keyDown(document.documentElement, { key: "k", code: "KeyK", ctrlKey: true });
    const search = await screen.findByRole("combobox", { name: "操作を探す" });
    const list = screen.getByRole("listbox", { name: "操作" });
    expect(within(list).getByRole("option", { name: "ゴールの一覧を開く" }).getAttribute("aria-selected")).toBe("true");
    fireEvent.change(search, { target: { value: "送信" } });
    expect(
      within(list)
        .getAllByRole("option")
        .map((o) => o.textContent),
    ).toEqual(["データの送信を開く"]);
    fireEvent.keyDown(search, { key: "Enter" });
    await waitFor(() => expect(router.state.location.pathname).toBe("/submit"));
    await waitFor(() => expect(screen.queryByRole("combobox", { name: "操作を探す" })).toBeNull());
  });

  it("opens the command list from the header button and moves the selection with the arrow keys", async () => {
    localStorage.clear();
    renderAt(routes, "/traces");
    fireEvent.click(await screen.findByRole("button", { name: "操作の一覧を開く" }));
    const search = await screen.findByRole("combobox", { name: "操作を探す" });
    fireEvent.change(search, { target: { value: "画面" } });
    fireEvent.keyDown(search, { key: "ArrowDown" });
    const selected = within(screen.getByRole("listbox", { name: "操作" })).getByRole("option", { selected: true });
    expect(selected.textContent).toBe("画面を明るい色にする");
    expect(search.getAttribute("aria-activedescendant")).toBe(selected.id);
    fireEvent.keyDown(search, { key: "Enter" });
    await waitFor(() => expect(document.documentElement.getAttribute("data-mantine-color-scheme")).toBe("light"));
    localStorage.clear();
  });

  it("says so when no command matches", async () => {
    renderAt(routes, "/traces");
    fireEvent.click(await screen.findByRole("button", { name: "操作の一覧を開く" }));
    fireEvent.change(await screen.findByRole("combobox", { name: "操作を探す" }), { target: { value: "存在しない" } });
    expect(screen.getByText("当てはまる操作はありません。")).toBeTruthy();
  });
});
