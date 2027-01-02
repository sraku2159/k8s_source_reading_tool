import { describe, expect, it, vi } from "vitest";
import { fontSizes } from "./fontSize";
import { sourceSizeCommands } from "./sourceSizeCommands";

const ids = (fontSize: number) =>
  sourceSizeCommands({ expansion: { expanded: false, toggle: () => {} }, fontSize, setFontSize: () => {} }).map(
    (c) => c.id,
  );

describe("sourceSizeCommands", () => {
  it("names the expand command after what it does now", () => {
    const label = (expanded: boolean) =>
      sourceSizeCommands({ expansion: { expanded, toggle: () => {} }, fontSize: 12, setFontSize: () => {} })[0]?.label;
    expect(label(false)).toBe("ソースコードを画面いっぱいに広げる");
    expect(label(true)).toBe("ソースコードを元の大きさに戻す");
  });

  it("moves to the next size and leaves out the direction that has no more sizes", () => {
    const setFontSize = vi.fn();
    const commands = sourceSizeCommands({
      expansion: { expanded: false, toggle: () => {} },
      fontSize: 12,
      setFontSize,
    });
    commands.find((c) => c.id === "source:font:larger")?.run();
    commands.find((c) => c.id === "source:font:smaller")?.run();
    expect(setFontSize.mock.calls).toEqual([[13], [11]]);
    expect(ids(fontSizes[0])).toEqual(["source:expand", "source:font:larger"]);
    expect(ids(fontSizes[fontSizes.length - 1] ?? 0)).toEqual(["source:expand", "source:font:smaller"]);
  });
});
