import {
  createTheme,
  type ConvertCSSVariablesInput,
  type CSSVariablesResolver,
  type MantineColorsTuple,
  type MantineThemeOverride,
} from "@mantine/core";
import { defaultTokens, type ColorRole, type DesignTokens } from "./tokens";

/**
 * 部品の color、c、bg に書ける色。色の役割（tokens.ts）と、Mantine が画面の色から決める dimmed と inherit と、
 * CSS 変数（`var(--mantine-color-flow-light)` など）だけを許す。red や orange のような色相の名前は型の誤りになる。
 */
type ThemeColorName = ColorRole | "dimmed" | "inherit" | `var(--${string})`;

declare module "@mantine/core" {
  export interface MantineThemeColorsOverride {
    colors: Record<ThemeColorName, MantineColorsTuple>;
  }

  export interface MantineThemeOther {
    /** テーマを作ったトークン。CSS 変数にできない値（Monaco のテーマ、SVG の動きの時間）を部品が読む。 */
    tokens: DesignTokens;
  }
}

/**
 * トークンの色を Mantine の色の表にする。役割ごとに1つの色として登録するので、Mantine は役割ごとに
 * --mantine-color-<役割>-filled などの CSS 変数を作る。土台の色（gray と dark）は Mantine が背景と文字に使う色を
 * 置き換える。部品からは使わないので、ThemeColorName には入れない。
 */
function colorsFromTokens(tokens: DesignTokens): MantineThemeOverride["colors"] {
  const colors = { ...tokens.colors, ...tokens.base };
  return colors;
}

/**
 * トークンから Mantine のテーマを作る（docs/decisions/0021-ui-component-library.md）。日本語は OS の日本語のフォントで、
 * コードは等幅のフォントで出す。開発ツールの密な画面なので、部品の大きさはやや小さめにそろえる。動きを減らす設定
 * （prefers-reduced-motion）のときは、Mantine の部品の動きを止める（自前の動きは motion.css で止める）。
 */
export function themeFromTokens(tokens: DesignTokens): MantineThemeOverride {
  return createTheme({
    colors: colorsFromTokens(tokens),
    primaryColor: "accent" satisfies ColorRole,
    fontFamily: tokens.font.body,
    fontFamilyMonospace: tokens.font.monospace,
    headings: { fontWeight: tokens.font.headingWeight },
    defaultRadius: tokens.radius.defaultRadius,
    radius: tokens.radius.scale,
    respectReducedMotion: true,
    components: {
      Button: { defaultProps: { size: "xs" } },
      ActionIcon: { defaultProps: { variant: "subtle" } },
      Table: { defaultProps: { verticalSpacing: 4, horizontalSpacing: "sm" } },
    },
    other: { tokens },
  });
}

/**
 * CSS（motion.css）が使う、色でないトークンの CSS 変数。色は Mantine が役割ごとに CSS 変数を作るので、ここには入れない。
 * 線を流れる点の時間（motion.flowDot）は SVG の属性に渡すので、PassingEdge がトークンから直接読む。
 */
export function cssVariablesFromTokens(tokens: DesignTokens): ConvertCSSVariablesInput {
  return {
    variables: {
      "--kd-motion-transition": tokens.motion.transition,
      "--kd-motion-glow": tokens.motion.glow,
      "--kd-motion-recording-pulse": tokens.motion.recordingPulse,
    },
    light: {},
    dark: {},
  };
}

/** MantineProvider に渡す CSS 変数の作り方。テーマに入れたトークンから作るので、テーマと食い違わない。 */
export const cssVariablesResolver: CSSVariablesResolver = (t) => cssVariablesFromTokens(t.other.tokens);

/** 今の見た目のテーマ。 */
export const theme = themeFromTokens(defaultTokens);
