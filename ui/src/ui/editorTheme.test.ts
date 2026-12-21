import { describe, expect, it } from "vitest";
import { otherTokens } from "../testing/tokens";
import { editorThemesFromTokens } from "./editorTheme";
import { syntaxKinds } from "./syntax";
import { defaultTokens } from "./tokens";

describe("editorThemesFromTokens", () => {
  it("makes a light and a dark theme named by the tokens", () => {
    const themes = editorThemesFromTokens(defaultTokens);
    expect(themes.map((t) => [t.name, t.data.base])).toEqual([
      ["kaidoku-light", "vs"],
      ["kaidoku-dark", "vs-dark"],
    ]);
  });

  it("puts the editor on the panel surface with a subtle current line", () => {
    const [light, dark] = editorThemesFromTokens(otherTokens);
    for (const [theme, s] of [
      [light, otherTokens.surface.light],
      [dark, otherTokens.surface.dark],
    ] as const) {
      expect(theme.data.colors["editor.background"]).toBe(s.panel);
      expect(theme.data.colors["editorGutter.background"]).toBe(s.panel);
      expect(theme.data.colors["editor.lineHighlightBackground"]).toBe(s.raised);
      expect(theme.data.colors["editor.lineHighlightBorder"]).toBe("#00000000");
    }
    expect(light.name).toBe("my-light");
    expect(dark.name).toBe("my-dark");
  });

  it("colors every kind of word with the syntax tokens, for Monarch and for semantic tokens", () => {
    const [light, dark] = editorThemesFromTokens(otherTokens);
    expect(light.data.rules).toEqual(
      syntaxKinds.map((k) => ({ token: k, foreground: "345678", fontStyle: k === "comment" ? "italic" : "" })),
    );
    expect(dark.data.rules.map((r) => r.foreground)).toEqual(syntaxKinds.map(() => "abcdef"));
    for (const theme of editorThemesFromTokens(defaultTokens)) {
      for (const rule of theme.data.rules) {
        expect(rule.foreground, rule.token).toMatch(/^[0-9a-f]{6}$/);
      }
    }
  });

  it("writes every color in a form Monaco reads", () => {
    for (const theme of editorThemesFromTokens(defaultTokens)) {
      for (const [key, color] of Object.entries(theme.data.colors)) {
        expect(color, key).toMatch(/^#([0-9a-f]{6}|[0-9a-f]{8})$/);
      }
    }
  });
});
