import { describe, expect, it } from "vitest";
import { defaultFontSize, fontSizes, largerFontSize, parseFontSize, smallerFontSize } from "./fontSize";

describe("parseFontSize", () => {
  it.each([
    ["16", 16],
    [null, defaultFontSize],
    ["", defaultFontSize],
    ["15", defaultFontSize],
    ["1000", defaultFontSize],
    ["large", defaultFontSize],
  ])("reads %j as %d", (raw, want) => {
    expect(parseFontSize(raw)).toBe(want);
  });
});

describe("largerFontSize and smallerFontSize", () => {
  it("go through every size and stop at both ends", () => {
    const up = [fontSizes[0] as number];
    for (let next = largerFontSize(up[0]); next !== undefined; next = largerFontSize(next)) {
      up.push(next);
    }
    expect(up).toEqual([...fontSizes]);
    const last = fontSizes[fontSizes.length - 1];
    expect(smallerFontSize(last)).toBe(fontSizes[fontSizes.length - 2]);
    expect(smallerFontSize(fontSizes[0])).toBeUndefined();
  });
});
