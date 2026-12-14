import { describe, expect, it } from "vitest";
import {
  composite,
  contrastRatio,
  grayRamp,
  oklchToHex,
  parseColor,
  rampFromColor,
  rampLightness,
  relativeLuminance,
  toHex,
  toHexWithAlpha,
  toOklch,
  withAlpha,
} from "./color";

describe("parseColor and toHex", () => {
  it.each([
    ["#fff", { r: 255, g: 255, b: 255, a: 1 }],
    ["#1b1d22", { r: 27, g: 29, b: 34, a: 1 }],
    ["#00000080", { r: 0, g: 0, b: 0, a: 128 / 255 }],
    ["rgba(10, 20, 30, 0.5)", { r: 10, g: 20, b: 30, a: 0.5 }],
    ["rgb(10 20 30)", { r: 10, g: 20, b: 30, a: 1 }],
  ])("reads %s", (color, want) => {
    expect(parseColor(color)).toEqual(want);
  });

  it("rejects a color it cannot read", () => {
    expect(() => parseColor("var(--x)")).toThrow();
  });

  it("writes #rrggbb and #rrggbbaa", () => {
    expect(toHex({ r: 27, g: 29, b: 34, a: 0.5 })).toBe("#1b1d22");
    expect(toHexWithAlpha({ r: 255, g: 0, b: 0, a: 0.5 })).toBe("#ff000080");
    expect(withAlpha("#ff8000", 0.25)).toBe("rgba(255, 128, 0, 0.25)");
  });
});

describe("contrastRatio", () => {
  it("measures the WCAG 2 ratio", () => {
    expect(contrastRatio("#000000", "#ffffff")).toBeCloseTo(21, 5);
    expect(contrastRatio("#ffffff", "#000000")).toBeCloseTo(21, 5);
    expect(contrastRatio("#777777", "#777777")).toBeCloseTo(1, 5);
    // WCAG の例でよく使う、白の上で 4.5:1 をわずかに超える灰色。
    expect(contrastRatio("#767676", "#ffffff")).toBeCloseTo(4.54, 2);
  });

  it("puts a translucent text color over the background first", () => {
    expect(composite("rgba(255, 255, 255, 0.5)", "#000000")).toBe("#808080");
    expect(contrastRatio("rgba(0, 0, 0, 0)", "#ffffff")).toBeCloseTo(1, 5);
  });
});

describe("OKLCH", () => {
  it("goes back to the same color", () => {
    for (const color of ["#1b1d22", "#8a9cf0", "#e58a8a", "#ffffff", "#000000"]) {
      expect(oklchToHex(toOklch(color))).toBe(color);
    }
  });

  it("lowers the chroma of a color sRGB cannot show, keeping the lightness", () => {
    const hex = oklchToHex({ l: 0.9, c: 0.4, h: 264 });
    expect(toOklch(hex).l).toBeCloseTo(0.9, 2);
    expect(toOklch(hex).c).toBeLessThan(0.4);
  });
});

describe("rampFromColor", () => {
  const ramp = rampFromColor("#8a9cf0");

  it("makes 10 shades from light to dark at the shared lightness", () => {
    expect(ramp).toHaveLength(10);
    ramp.forEach((shade, i) => expect(toOklch(shade).l, `${i}`).toBeCloseTo(rampLightness[i], 2));
    for (let i = 1; i < 10; i++) {
      expect(relativeLuminance(ramp[i]), `${i}`).toBeLessThan(relativeLuminance(ramp[i - 1]));
    }
  });

  it("keeps the hue of the base color and stays soft", () => {
    const base = toOklch("#8a9cf0");
    for (const shade of ramp.slice(2, 9)) {
      expect(Math.abs(toOklch(shade).h - base.h)).toBeLessThan(4);
      expect(toOklch(shade).c).toBeLessThanOrEqual(base.c + 0.005);
    }
  });

  it("gives the same lightness to every hue", () => {
    const red = rampFromColor("#e58a8a");
    red.forEach((shade, i) => expect(toOklch(shade).l).toBeCloseTo(toOklch(ramp[i]).l, 2));
  });
});

describe("grayRamp", () => {
  it("makes 10 grays at the given lightness", () => {
    const l = [0.9, 0.8, 0.7, 0.6, 0.5, 0.4, 0.3, 0.25, 0.2, 0.15];
    const ramp = grayRamp(l, 265, 0.01);
    ramp.forEach((shade, i) => {
      expect(toOklch(shade).l).toBeCloseTo(l[i], 2);
      expect(toOklch(shade).c).toBeLessThan(0.015);
    });
  });

  it("needs 10 values", () => {
    expect(() => grayRamp([0.5], 0, 0)).toThrow();
  });
});
