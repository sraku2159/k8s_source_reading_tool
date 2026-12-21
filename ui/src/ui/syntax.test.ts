import { describe, expect, it } from "vitest";
import { contrastRatio } from "./color";
import { minSyntaxContrast, readableShade, syntaxKinds, syntaxKindDescriptions } from "./syntax";
import { tones } from "./tones";

describe("syntax colors", () => {
  it("are readable on the panel and the raised surface in every tone, light and dark", () => {
    for (const { tokens } of tones) {
      for (const scheme of ["light", "dark"] as const) {
        const s = tokens.surface[scheme];
        for (const k of syntaxKinds) {
          const { color } = tokens.syntax[scheme][k];
          for (const bg of [s.panel, s.raised]) {
            expect(contrastRatio(color, bg), `${scheme} ${k} on ${bg}`).toBeGreaterThanOrEqual(minSyntaxContrast);
          }
        }
      }
    }
  });

  it("set comments and type parameters in italic", () => {
    const { syntax } = tones[0]?.tokens ?? { syntax: undefined };
    expect(syntax?.light.comment.italic).toBe(true);
    expect(syntax?.dark.typeParameter.italic).toBe(true);
    expect(syntax?.light.localVariable.italic).toBe(false);
  });

  it("describe every kind", () => {
    for (const k of syntaxKinds) {
      expect(syntaxKindDescriptions[k]).not.toBe("");
    }
  });
});

describe("readableShade", () => {
  it("darkens on a light background and lightens on a dark one until the contrast is enough", () => {
    const onLight = readableShade("#7fb2e5", ["#ffffff"], 0.62, -0.01);
    const onDark = readableShade("#7fb2e5", ["#000000"], 0.3, 0.01);
    expect(contrastRatio(onLight, "#ffffff")).toBeGreaterThanOrEqual(minSyntaxContrast);
    expect(contrastRatio(onDark, "#000000")).toBeGreaterThanOrEqual(minSyntaxContrast);
  });

  it("returns the end of the range when no shade is readable", () => {
    expect(readableShade("#7fb2e5", ["#777777"], 0.9, 0.01)).toBe("#ffffff");
  });
});
