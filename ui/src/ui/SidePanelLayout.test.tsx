import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { SidePanelLayout } from "./SidePanelLayout";
import { UiProvider } from "./UiProvider";

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

const show = () =>
  render(
    <UiProvider>
      <SidePanelLayout id="t" main={<p>本文</p>} side={<p>横</p>} />
    </UiProvider>,
  );

// 大きさは jsdom では計算されないので、広げたあとの幅は e2e/tests/read.e2e.ts で確かめる。
describe("SidePanelLayout", () => {
  it("puts the panel beside the page with a button to widen it", () => {
    show();
    expect(screen.getByRole("separator", { name: "横のパネルの幅を変える" }).getAttribute("aria-orientation")).toBe(
      "vertical",
    );
    expect(screen.getByRole("button", { name: "パネルを広げる" })).toBeTruthy();
  });

  it("puts the panel below the page on a narrow screen", () => {
    const matchMedia = window.matchMedia;
    vi.spyOn(window, "matchMedia").mockImplementation((query) => ({
      ...matchMedia(query),
      matches: query.includes("max-width"),
    }));
    show();
    expect(screen.getByRole("separator", { name: "横のパネルの幅を変える" }).getAttribute("aria-orientation")).toBe(
      "horizontal",
    );
  });
});
