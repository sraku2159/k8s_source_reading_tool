import { act, cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { routes } from "../../routes";
import { renderAt } from "../../testing/routeContract";
import { otherTokens } from "../../testing/tokens";
import { colorRoles, defaultTokens } from "../../ui/tokens";
import { UiProvider } from "../../ui/UiProvider";
import { ComponentGalleryPage } from "./ComponentGalleryPage";
import { gallerySections } from "./gallerySections";

afterEach(cleanup);

const columns = ["明るい色", "暗い色"] as const;

/** ページに出た Mantine の CSS（style 要素）をつないだもの。 */
const pageCss = () =>
  [...document.querySelectorAll("style[data-mantine-styles]")].map((s) => s.textContent ?? "").join("\n");

describe("ComponentGalleryPage", () => {
  it("shows the same gallery in a light and a dark column at /dev/components", async () => {
    renderAt(routes, "/dev/components");
    // ページは開いたときに読む。ほかのテストと同時に流すと、最初の読み込みに1秒より長くかかることがあるので、長めに待つ。
    for (const name of columns) {
      const column = await screen.findByRole("region", { name }, { timeout: 4000 });
      for (const section of gallerySections) {
        expect(within(column).getByRole("region", { name: section.title }), `${name} ${section.title}`).toBeTruthy();
      }
      for (const role of colorRoles) {
        expect(within(column).getAllByText(role).length, `${name} ${role}`).toBeGreaterThan(0);
      }
    }
  });

  it("scopes each column to its own color scheme without changing the page's", async () => {
    // ページの Provider を先に描いてから移る。列の Provider が後から html の画面の色を書き換えないことを確かめる。
    const { router } = renderAt(routes, "/");
    await act(async () => {
      await router.navigate("/dev/components");
    });
    await screen.findByRole("region", { name: "暗い色" });
    // ページの画面の色は、デフォルトの暗い色のまま。
    expect(document.documentElement.getAttribute("data-mantine-color-scheme")).toBe("dark");
    const css = pageCss();
    for (const [name, scheme] of [
      ["明るい色", "light"],
      ["暗い色", "dark"],
    ] as const) {
      const column = await screen.findByRole("region", { name });
      expect(column.getAttribute("data-mantine-color-scheme")).toBe(scheme);
      const selector = `[data-kd-theme-scope="${column.getAttribute("data-kd-theme-scope")}"]`;
      // 列の要素に、その列の画面の色の CSS 変数が付く。
      expect(css).toContain(`${selector}[data-mantine-color-scheme="${scheme}"]{`);
      expect(getComputedStyle(column).getPropertyValue("--mantine-color-scheme").trim()).toBe(scheme);
    }
  });

  it("shows the surfaces and lines of each column's color scheme", async () => {
    renderAt(routes, "/dev/components");
    for (const [name, scheme] of [
      ["明るい色", "light"],
      ["暗い色", "dark"],
    ] as const) {
      const column = await screen.findByRole("region", { name });
      const section = within(column).getByRole("region", { name: "背景と線" });
      expect(within(section).getByText(defaultTokens.surface[scheme].app)).toBeTruthy();
      expect(within(section).getByText("--kd-line")).toBeTruthy();
      expect(getComputedStyle(column).getPropertyValue("--kd-surface-panel").trim()).toBe(
        defaultTokens.surface[scheme].panel,
      );
    }
  });

  it("opens the dialog inside the column, in the column's color scheme", async () => {
    renderAt(routes, "/dev/components");
    const column = await screen.findByRole("region", { name: "暗い色" });
    fireEvent.click(within(column).getByRole("button", { name: "ダイアログを開く" }));
    expect(await within(column).findByText("ダイアログの本文は1行にする。")).toBeTruthy();
  });

  it("renders the gallery from another set of tokens", () => {
    render(
      <UiProvider>
        <ComponentGalleryPage tokens={otherTokens} />
      </UiProvider>,
    );
    for (const name of columns) {
      const column = screen.getByRole("region", { name });
      expect(within(column).getByText("120ms")).toBeTruthy();
      expect(getComputedStyle(column).getPropertyValue("--mantine-color-danger-6").trim()).toBe("#123456");
    }
  });
});
