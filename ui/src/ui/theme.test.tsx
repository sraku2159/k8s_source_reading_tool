import {
  DEFAULT_THEME,
  deepMerge,
  defaultCssVariablesResolver,
  mergeMantineTheme,
  type MantineColorsTuple,
} from "@mantine/core";
import { cleanup, render } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { composite, contrastRatio, rampFromColor } from "./color";
import { cssVariablesFromTokens, cssVariablesResolver, themeFromTokens } from "./theme";
import { toneById, toneKey, tones } from "./tones";
import { colorRoles, defaultRoleBases, defaultTokens, type DesignTokens } from "./tokens";
import { otherTokens, tuple } from "../testing/tokens";
import { UiProvider } from "./UiProvider";

afterEach(cleanup);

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

  it("makes every role's shades from its soft base color", () => {
    for (const role of colorRoles) {
      expect(defaultTokens.colors[role], role).toEqual(rampFromColor(defaultRoleBases[role]));
    }
  });

  it("rounds the corners a little more and shortens the transition", () => {
    const theme = mergeMantineTheme(DEFAULT_THEME, themeFromTokens(defaultTokens));
    expect(theme.defaultRadius).toBe("md");
    expect(theme.radius).toEqual({ xs: "4px", sm: "6px", md: "8px", lg: "12px", xl: "16px" });
    expect(defaultTokens.motion.transition).toBe("150ms");
  });

  it("uses the Monaco themes made from the tokens", () => {
    expect(defaultTokens.editor).toEqual({ light: "kaidoku-light", dark: "kaidoku-dark" });
  });

  it("puts the surface classes on the Mantine components that draw panels and floating things", () => {
    const components = themeFromTokens(defaultTokens).components ?? {};
    const classNames = (name: string) => components[name]?.classNames;
    expect(classNames("Paper")).toEqual({ root: "kd-surface-panel" });
    expect(classNames("Card")).toEqual({ root: "kd-surface-panel" });
    expect(classNames("Modal")).toEqual({ content: "kd-surface-raised", header: "kd-surface-raised" });
    expect(classNames("Popover")).toEqual({ dropdown: "kd-surface-raised" });
    expect(classNames("AppShell")).toEqual({ root: "kd-shell", header: "kd-surface-app", navbar: "kd-surface-app" });
    expect(classNames("Table")).toEqual({ table: "kd-table" });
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
      "--kd-motion-transition": "150ms",
      "--kd-motion-glow": "2.2s",
      "--kd-motion-recording-pulse": "1.8s",
    });
  });

  it("turns the surfaces of each color scheme into CSS variables and points Mantine's at them", () => {
    const { light, dark } = cssVariablesFromTokens(otherTokens);
    for (const [vars, s] of [
      [light, otherTokens.surface.light],
      [dark, otherTokens.surface.dark],
    ] as const) {
      expect(vars).toMatchObject({
        "--kd-surface-app": s.app,
        "--kd-surface-panel": s.panel,
        "--kd-surface-raised": s.raised,
        "--kd-line": s.line,
        "--kd-line-strong": s.lineStrong,
        "--mantine-color-body": "var(--kd-surface-app)",
        "--mantine-color-default-border": "var(--kd-line)",
      });
    }
    expect(dark["--mantine-color-default"]).toBe("var(--kd-surface-raised)");
  });

  it("turns the syntax colors of each color scheme into CSS variables", () => {
    const { light, dark } = cssVariablesFromTokens(otherTokens);
    expect(light).toMatchObject({
      "--kd-syntax-localVariable": "#345678",
      "--kd-syntax-localVariable-style": "normal",
      "--kd-syntax-comment-style": "italic",
    });
    expect(dark).toMatchObject({ "--kd-syntax-field": "#abcdef", "--kd-syntax-field-style": "normal" });
  });

  it("makes the light colors of the dark scheme a thin layer of the filled color", () => {
    const { dark } = cssVariablesFromTokens(defaultTokens);
    // 塗りの 4 番の色を薄く重ねる。Mantine のデフォルト（9 番の色を暗くした濁った色）にしない。
    expect(dark["--mantine-color-highlight-light"]).toMatch(/^rgba\(\d+, \d+, \d+, 0\.14\)$/);
    expect(dark["--mantine-color-flow-outline"]).toBe("var(--mantine-color-flow-4)");
  });

  it("reads the tokens that the theme was built from", () => {
    const theme = mergeMantineTheme(DEFAULT_THEME, themeFromTokens(otherTokens));
    const vars = cssVariablesResolver(theme);
    expect(vars.variables).toEqual({
      "--kd-motion-transition": "120ms",
      "--kd-motion-glow": "3s",
      "--kd-motion-recording-pulse": "2s",
    });
    expect(vars.dark["--kd-surface-app"]).toBe("#101010");
  });
});

/**
 * Mantine が作る CSS 変数と、このテーマが足す CSS 変数を合わせ、画面の色 scheme での name の値を、var(...) を
 * たどって色の値にする。ページに出る CSS 変数と同じ合わせ方（Mantine の getMergedVariables）にする。
 */
function resolver(scheme: "light" | "dark", tokens: DesignTokens = defaultTokens) {
  const theme = mergeMantineTheme(DEFAULT_THEME, themeFromTokens(tokens));
  const vars = deepMerge(defaultCssVariablesResolver(theme), cssVariablesResolver(theme));
  const resolve = (name: `--${string}`): string => {
    const value: string | undefined = vars[scheme][name] ?? vars.variables[name];
    if (value === undefined) {
      throw new Error(`CSS 変数がない: ${name}`);
    }
    const ref = /^var\(--([^),\s]+)\)$/.exec(value);
    return ref ? resolve(`--${ref[1]}`) : value;
  };
  return resolve;
}

describe.each(tones.map((t) => [t.id, t.tokens] as const))("contrast of the %s tone (WCAG AA, 4.5:1)", (_, tokens) => {
  const AA = 4.5;

  describe.each(["light", "dark"] as const)("%s", (scheme) => {
    const v = resolver(scheme, tokens);
    const text = v("--mantine-color-text");
    const dimmed = v("--mantine-color-dimmed");
    const app = v("--kd-surface-app");
    const panel = v("--kd-surface-panel");
    const raised = v("--kd-surface-raised");

    it.each([
      ["body text on the app background", text, app],
      ["body text on a panel", text, panel],
      ["body text on a floating thing", text, raised],
      ["dimmed text on a panel", dimmed, panel],
      ["dimmed text on a floating thing", dimmed, raised],
      ["text of an accent filled button", v("--mantine-primary-color-contrast"), v("--mantine-primary-color-filled")],
      ["source text on the highlighted line", text, composite(v("--mantine-color-highlight-light"), panel)],
    ])("%s", (_, fg, bg) => {
      expect(contrastRatio(fg, bg)).toBeGreaterThanOrEqual(AA);
    });

    it.each(colorRoles)("text in the %s color on a panel and on its light background", (role) => {
      expect(contrastRatio(v(`--mantine-color-${role}-text`), panel)).toBeGreaterThanOrEqual(AA);
      const light = composite(v(`--mantine-color-${role}-light`), panel);
      expect(contrastRatio(v(`--mantine-color-${role}-light-color`), light)).toBeGreaterThanOrEqual(AA);
    });
  });
});

describe("the default tone", () => {
  it("keeps the dark app background at a soft dark gray", () => {
    expect(resolver("dark")("--mantine-color-body")).toBe("#1b1d22");
  });
});

describe("UiProvider", () => {
  it("puts the CSS variables of the color roles, the surfaces and the motion on the page", () => {
    render(<UiProvider>本文</UiProvider>);
    const css = [...document.querySelectorAll("style[data-mantine-styles]")].map((s) => s.textContent).join("\n");
    expect(css).toContain("--mantine-color-flow-filled");
    expect(css).toContain("--mantine-color-recording-filled");
    expect(css).toContain("--mantine-color-danger-light");
    expect(css).toContain("--kd-motion-glow: 2.2s");
    expect(css).toContain("--kd-motion-recording-pulse: 1.8s");
    expect(css).toContain(`--kd-surface-app: ${defaultTokens.surface.dark.app}`);
    expect(css).toContain(`--kd-surface-app: ${defaultTokens.surface.light.app}`);
  });

  it("shows the dark colors unless the reader chose others", () => {
    localStorage.clear();
    render(<UiProvider>本文</UiProvider>);
    const root = document.documentElement;
    expect(root.getAttribute("data-mantine-color-scheme")).toBe("dark");
    // jsdom は var(...) をたどった値を返す。Mantine のページの背景と縁の色が、トークンの暗い色の値になる。
    const style = getComputedStyle(root);
    expect(style.getPropertyValue("--mantine-color-body").trim()).toBe(defaultTokens.surface.dark.app);
    expect(style.getPropertyValue("--mantine-color-default-border").trim()).toBe(defaultTokens.surface.dark.line);
  });

  it("builds the theme from the tone the reader chose before", () => {
    const warm = toneById("warmGray").tokens;
    const storage = { getItem: (key: string) => (key === toneKey ? "warmGray" : null), setItem: () => {} };
    render(<UiProvider toneStorage={storage}>本文</UiProvider>);
    const style = getComputedStyle(document.documentElement);
    expect(style.getPropertyValue("--mantine-color-body").trim()).toBe(warm.surface.dark.app);
  });

  it("keeps the colors the reader chose", () => {
    localStorage.setItem("mantine-color-scheme-value", "light");
    render(<UiProvider>本文</UiProvider>);
    expect(document.documentElement.getAttribute("data-mantine-color-scheme")).toBe("light");
    localStorage.clear();
  });
});
