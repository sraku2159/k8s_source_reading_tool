import { DEFAULT_THEME, mergeMantineTheme, type MantineColorsTuple } from "@mantine/core";
import { cleanup, render } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { cssVariablesFromTokens, cssVariablesResolver, themeFromTokens } from "./theme";
import { colorRoles, defaultTokens, type ColorRole, type DesignTokens } from "./tokens";
import { UiProvider } from "./UiProvider";

afterEach(cleanup);

/** 10 個の色の並び。shade の色を全部に置く。 */
const tuple = (shade: string): MantineColorsTuple => [
  shade,
  shade,
  shade,
  shade,
  shade,
  shade,
  shade,
  shade,
  shade,
  shade,
];

/** defaultTokens と値がすべて違う、テストのためのトークン。別のテーマを作れることを確かめる。 */
const otherTokens: DesignTokens = {
  colors: Object.fromEntries(colorRoles.map((r) => [r, tuple("#123456")])) as Record<ColorRole, MantineColorsTuple>,
  base: { gray: tuple("#eeeeee"), dark: tuple("#222222") },
  radius: { defaultRadius: "lg", scale: { xs: "4px", sm: "6px", md: "10px", lg: "14px", xl: "20px" } },
  font: { body: "sans-serif", monospace: "monospace", headingWeight: "700" },
  motion: { transition: "120ms", glow: "3s", recordingPulse: "2s", flowDot: "2.5s" },
  editor: { light: "my-light", dark: "my-dark" },
};

/** Mantine のデフォルトの色を色相の名前で引く（theme.ts の型の拡張で、色の名前の型は役割の名前だけになるため）。 */
const mantineColors = DEFAULT_THEME.colors as unknown as Record<string, MantineColorsTuple>;

describe("themeFromTokens", () => {
  it("registers every color role as a Mantine color with 10 shades", () => {
    const colors = themeFromTokens(defaultTokens).colors ?? {};
    for (const role of colorRoles) {
      expect(colors[role], role).toHaveLength(10);
      expect(colors[role], role).toEqual(defaultTokens.colors[role]);
    }
  });

  it("uses the accent role as the primary color", () => {
    expect(themeFromTokens(defaultTokens).primaryColor).toBe("accent");
    expect(themeFromTokens(otherTokens).primaryColor).toBe("accent");
  });

  it("keeps the colors of the screen as they were before the tokens", () => {
    // 色の役割を足す前に部品が使っていた Mantine の色。見た目を変えていないことを確かめる。
    const before: Record<ColorRole, string> = {
      accent: "blue",
      info: "blue",
      success: "green",
      danger: "red",
      warning: "yellow",
      recording: "yellow",
      highlight: "yellow",
      flow: "orange",
      flowTrail: "yellow",
      mismatch: "orange",
      restart: "orange",
      snapshot: "teal",
      tag: "grape",
      progress: "yellow",
      stopping: "grape",
      neutral: "gray",
    };
    for (const role of colorRoles) {
      expect(defaultTokens.colors[role], role).toEqual(mantineColors[before[role]]);
    }
    const theme = mergeMantineTheme(DEFAULT_THEME, themeFromTokens(defaultTokens));
    expect(theme.radius).toEqual(DEFAULT_THEME.radius);
    expect(theme.defaultRadius).toBe("sm");
  });

  it("builds a different theme from a different set of tokens", () => {
    const theme = mergeMantineTheme(DEFAULT_THEME, themeFromTokens(otherTokens));
    expect(theme.colors.danger).toEqual(tuple("#123456"));
    expect(theme.colors.accent).toEqual(tuple("#123456"));
    // 土台の色（gray と dark）も置き換わる。
    const base = theme.colors as unknown as Record<string, MantineColorsTuple>;
    expect(base.gray).toEqual(tuple("#eeeeee"));
    expect(base.dark).toEqual(tuple("#222222"));
    expect(theme.radius.md).toBe("10px");
    expect(theme.defaultRadius).toBe("lg");
    expect(theme.fontFamily).toBe("sans-serif");
    expect(theme.fontFamilyMonospace).toBe("monospace");
    expect(theme.headings.fontWeight).toBe("700");
    expect(theme.other.tokens).toBe(otherTokens);
  });
});

describe("cssVariablesFromTokens", () => {
  it("turns the motion tokens into CSS variables", () => {
    expect(cssVariablesFromTokens(defaultTokens).variables).toEqual({
      "--kd-motion-transition": "200ms",
      "--kd-motion-glow": "2.2s",
      "--kd-motion-recording-pulse": "1.8s",
    });
  });

  it("reads the tokens that the theme was built from", () => {
    const theme = mergeMantineTheme(DEFAULT_THEME, themeFromTokens(otherTokens));
    expect(cssVariablesResolver(theme).variables).toEqual({
      "--kd-motion-transition": "120ms",
      "--kd-motion-glow": "3s",
      "--kd-motion-recording-pulse": "2s",
    });
  });
});

describe("UiProvider", () => {
  it("puts the CSS variables of the color roles and the motion on the page", () => {
    render(<UiProvider>本文</UiProvider>);
    const css = [...document.querySelectorAll("style[data-mantine-styles]")].map((s) => s.textContent).join("\n");
    expect(css).toContain("--mantine-color-flow-filled");
    expect(css).toContain("--mantine-color-recording-filled");
    expect(css).toContain("--mantine-color-danger-light");
    expect(css).toContain("--kd-motion-glow: 2.2s");
    expect(css).toContain("--kd-motion-recording-pulse: 1.8s");
  });
});
