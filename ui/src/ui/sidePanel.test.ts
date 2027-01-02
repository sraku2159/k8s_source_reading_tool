import { describe, expect, it, vi } from "vitest";
import { isWide, panelCommands, parsePanel, parseSidePanelSize, sidePanelSizes } from "./sidePanel";

describe("parsePanel", () => {
  const panels = ["a", "b"] as const;
  it.each([
    ["a", "a"],
    ["b", "b"],
    ["old", "b"],
    [null, "a"],
    ["", "a"],
    ["unknown", "a"],
    ["toString", "a"],
  ] as const)("reads %s as %s", (value, want) => {
    expect(parsePanel(panels, value, { old: "b" })).toBe(want);
  });
});

describe("panelCommands", () => {
  it("opens every tab but the current one", () => {
    const select = vi.fn();
    const commands = panelCommands({
      prefix: "p",
      panels: ["a", "b", "c"],
      labels: { a: "甲", b: "乙", c: "丙" },
      current: "b",
      select,
    });
    expect(commands.map((c) => [c.id, c.label])).toEqual([
      ["p:panel:a", "横のパネルで「甲」を開く"],
      ["p:panel:c", "横のパネルで「丙」を開く"],
    ]);
    commands[1]?.run();
    expect(select).toHaveBeenCalledWith("c");
  });
});

describe("isWide", () => {
  it("tells the widened size from the first size, allowing for a fraction left by dragging", () => {
    expect([sidePanelSizes.normal, 58, 59.4, sidePanelSizes.wide].map(isWide)).toEqual([false, false, true, true]);
  });
});

describe("parseSidePanelSize", () => {
  it.each([
    ["42.5", 42.5],
    ["20", 20],
    ["60", 60],
    ["19.9", sidePanelSizes.normal],
    ["61", sidePanelSizes.normal],
    ["", sidePanelSizes.normal],
    ["wide", sidePanelSizes.normal],
    [null, sidePanelSizes.normal],
  ])("reads %j as %d", (raw, want) => {
    expect(parseSidePanelSize(raw)).toBe(want);
  });
});
