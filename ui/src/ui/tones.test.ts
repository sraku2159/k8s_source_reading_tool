import { describe, expect, it } from "vitest";
import { contrastRatio } from "./color";
import {
  defaultToneId,
  parseTone,
  readTone,
  toneById,
  toneIds,
  toneKey,
  tones,
  writeTone,
  type ToneStorage,
} from "./tones";
import { defaultTokens } from "./tokens";

/** フェイクの保存先。broken にすると、読み書きのたびにエラーを投げる（ブラウザの設定で localStorage を使えないときの代わり）。 */
function fakeStorage(
  initial: Record<string, string> = {},
  broken = false,
): ToneStorage & { data: Record<string, string> } {
  const data = { ...initial };
  return {
    data,
    getItem: (key) => {
      if (broken) throw new Error("使えない");
      return data[key] ?? null;
    },
    setItem: (key, value) => {
      if (broken) throw new Error("使えない");
      data[key] = value;
    },
  };
}

describe("tones", () => {
  it("lists every tone once, with the default first", () => {
    expect(tones.map((t) => t.id)).toEqual([...toneIds]);
    expect(tones[0].id).toBe(defaultToneId);
    expect(new Set(tones.map((t) => t.label)).size).toBe(tones.length);
  });

  it("keeps the default tone at the default tokens", () => {
    expect(toneById(defaultToneId).tokens).toBe(defaultTokens);
  });

  it("changes only the grays and the Monaco theme names between tones", () => {
    for (const { id, tokens } of tones) {
      expect(tokens.colors, id).toBe(defaultTokens.colors);
      expect(tokens.radius, id).toEqual(defaultTokens.radius);
      expect(tokens.font, id).toEqual(defaultTokens.font);
      expect(tokens.motion, id).toEqual(defaultTokens.motion);
      expect(tokens.base.dark).toHaveLength(10);
      expect(tokens.base.gray).toHaveLength(10);
      expect(tokens.surface.dark.app, id).toMatch(/^#[0-9a-f]{6}$/);
    }
  });

  it("gives each tone its own grays and its own Monaco theme names", () => {
    expect(new Set(tones.map((t) => t.tokens.surface.dark.app)).size).toBe(tones.length);
    expect(new Set(tones.map((t) => t.tokens.surface.light.panel)).size).toBe(tones.length);
    expect(new Set(tones.flatMap((t) => [t.tokens.editor.light, t.tokens.editor.dark])).size).toBe(tones.length * 2);
  });

  it("keeps the same step between the dark background, the panel and the floating things in every tone", () => {
    for (const { id, tokens } of tones) {
      const d = tokens.surface.dark;
      // 明るさの並びは同じなので、隣り合う背景の差は、どの色調でもわずかで、同じくらいになる。
      expect(contrastRatio(d.panel, d.app), id).toBeGreaterThan(1.05);
      expect(contrastRatio(d.panel, d.app), id).toBeLessThan(1.3);
      expect(contrastRatio(d.raised, d.panel), id).toBeGreaterThan(1.05);
    }
  });
});

describe("parseTone", () => {
  it("reads a known tone and falls back to the default otherwise", () => {
    expect(parseTone("warmGray")).toBe("warmGray");
    expect(parseTone(null)).toBe(defaultToneId);
    expect(parseTone("pink")).toBe(defaultToneId);
  });
});

describe("readTone and writeTone", () => {
  it("keeps the chosen tone in the storage", () => {
    const storage = fakeStorage();
    writeTone(storage, "greenGray");
    expect(storage.data[toneKey]).toBe("greenGray");
    expect(readTone(storage)).toBe("greenGray");
  });

  it("uses the default tone when there is no storage or it cannot be used", () => {
    expect(readTone(undefined)).toBe(defaultToneId);
    const broken = fakeStorage({ [toneKey]: "gray" }, true);
    expect(readTone(broken)).toBe(defaultToneId);
    expect(() => writeTone(broken, "gray")).not.toThrow();
  });
});
