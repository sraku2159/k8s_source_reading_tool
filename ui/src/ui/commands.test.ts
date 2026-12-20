import { describe, expect, it, vi } from "vitest";
import {
  buildCommands,
  filterCommands,
  moveSelection,
  normalizeQuery,
  shortcutBindings,
  type Command,
  type CommandSources,
} from "./commands";

function sources(overrides: Partial<CommandSources> = {}): CommandSources {
  return {
    pages: [
      { to: "/", label: "全体図" },
      { to: "/traces", label: "トレース" },
    ],
    navigate: vi.fn(),
    colorSchemes: [
      { value: "auto", label: "OS に合わせる" },
      { value: "light", label: "明るい" },
      { value: "dark", label: "暗い" },
    ],
    setColorScheme: vi.fn(),
    tones: [
      { id: "blueGray", label: "青みの灰色" },
      { id: "warmGray", label: "暖かい灰色" },
    ],
    setTone: vi.fn(),
    menuCollapsed: false,
    toggleMenu: vi.fn(),
    ...overrides,
  };
}

const labels = (cs: readonly Command[]) => cs.map((c) => c.label);

describe("buildCommands", () => {
  it("lists the pages, the colors of the screen, the tones and the menu", () => {
    expect(labels(buildCommands(sources()))).toEqual([
      "全体図を開く",
      "トレースを開く",
      "画面の色を OS に合わせる",
      "画面を明るい色にする",
      "画面を暗い色にする",
      "色調を青みの灰色にする",
      "色調を暖かい灰色にする",
      "メニューを畳む",
    ]);
  });

  it("names the menu command by the state of the menu", () => {
    expect(labels(buildCommands(sources({ menuCollapsed: true }))).at(-1)).toBe("メニューを広げる");
  });

  it("runs what each command is for", () => {
    const s = sources();
    const byLabel = (label: string) => buildCommands(s).find((c) => c.label === label);
    byLabel("トレースを開く")?.run();
    byLabel("画面を明るい色にする")?.run();
    byLabel("色調を暖かい灰色にする")?.run();
    byLabel("メニューを畳む")?.run();
    expect(s.navigate).toHaveBeenCalledWith("/traces");
    expect(s.setColorScheme).toHaveBeenCalledWith("light");
    expect(s.setTone).toHaveBeenCalledWith("warmGray");
    expect(s.toggleMenu).toHaveBeenCalledOnce();
  });

  it("puts the command that goes back to the goal first, only while there is one", () => {
    const s = sources({ returnGoal: { to: "/traces/t1/read/s2?panel=values", label: "ステップ s2 を読む" } });
    const [first] = buildCommands(s);
    expect(first.label).toBe("「ステップ s2 を読む」に戻る");
    expect(filterCommands(buildCommands(s), "ゴール").map((c) => c.id)).toEqual(["return-goal"]);
    first.run();
    expect(s.navigate).toHaveBeenCalledWith("/traces/t1/read/s2?panel=values");
    expect(buildCommands(sources()).some((c) => c.id === "return-goal")).toBe(false);
  });

  it("gives every command its own id", () => {
    const ids = buildCommands(sources()).map((c) => c.id);
    expect(new Set(ids).size).toBe(ids.length);
  });
});

describe("filterCommands", () => {
  const commands = buildCommands(sources());

  it("returns every command when nothing is typed", () => {
    expect(filterCommands(commands, "  ")).toHaveLength(commands.length);
  });

  it("keeps the commands whose label or keywords hold every typed word", () => {
    expect(labels(filterCommands(commands, "色調 暖か"))).toEqual(["色調を暖かい灰色にする"]);
    expect(labels(filterCommands(commands, "/traces"))).toEqual(["トレースを開く"]);
    expect(labels(filterCommands(commands, "ナビ"))).toEqual(["メニューを畳む"]);
  });

  it("puts the commands whose label starts with the first word first", () => {
    expect(labels(filterCommands(commands, "画面")).slice(0, 3)).toEqual([
      "画面の色を OS に合わせる",
      "画面を明るい色にする",
      "画面を暗い色にする",
    ]);
  });

  it("ignores the case and the width of letters", () => {
    expect(labels(filterCommands(commands, "ｏｓ"))).toEqual(["画面の色を OS に合わせる"]);
  });

  it("returns nothing when no command matches", () => {
    expect(filterCommands(commands, "存在しない操作")).toEqual([]);
  });
});

describe("normalizeQuery", () => {
  it("trims and lowercases", () => {
    expect(normalizeQuery("  ABC ")).toBe("abc");
  });
});

describe("moveSelection", () => {
  it("moves within the list and wraps around at the ends", () => {
    expect(moveSelection(0, 1, 3)).toBe(1);
    expect(moveSelection(2, 1, 3)).toBe(0);
    expect(moveSelection(0, -1, 3)).toBe(2);
    expect(moveSelection(0, 1, 0)).toBe(0);
  });
});

describe("shortcutBindings", () => {
  it("binds only the commands with a shortcut, by the lower-case key, and keeps the first of the same key", () => {
    const calls: string[] = [];
    const command = (id: string, shortcut?: string): Command => ({
      id,
      group: "このページ",
      label: id,
      shortcut,
      run: () => calls.push(id),
    });
    const bindings = shortcutBindings([command("a", "J"), command("b"), command("c", "j"), command("d", "K")]);
    expect(bindings.map(([key]) => key)).toEqual(["j", "k"]);
    bindings.forEach(([, run]) => run());
    expect(calls).toEqual(["a", "d"]);
  });
});
