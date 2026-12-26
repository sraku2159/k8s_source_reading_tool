import {
  createTheme,
  type ConvertCSSVariablesInput,
  type CSSVariablesResolver,
  type MantineColorsTuple,
  type MantineThemeOverride,
} from "@mantine/core";
import { withAlpha } from "./color";
import { syntaxKinds, type SyntaxScheme } from "./syntax";
import { colorRoles, type ColorRole, type DesignTokens, type SurfaceTokens } from "./tokens";

/**
 * 部品の color、c、bg に書ける色。色の役割（tokens.ts）と、Mantine が画面の色から決める dimmed と inherit と、
 * CSS 変数（`var(--mantine-color-flow-light)` など）だけを許す。red や orange のような色相の名前は型のエラーになる。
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
 * --mantine-color-<役割>-filled などの CSS 変数を作る。灰色の並び（gray と dark）は Mantine が文字、入力の枠、hover の
 * 背景に使う色を置き換える。部品からは使わないので、ThemeColorName には入れない。
 */
function colorsFromTokens(tokens: DesignTokens): MantineThemeOverride["colors"] {
  const colors = { ...tokens.colors, ...tokens.base };
  return colors;
}

/**
 * 色の塗りに使う番号。明るい色の画面は 7 番、暗い色の画面は 4 番（color.ts の rampLightness）。
 * 7 番は白い文字と、4 番は暗い文字と、どちらも 4.5:1 以上の差になる（theme.test.tsx で確かめる）。
 * autoContrast で、Mantine が塗りの明るさから文字の色（theme.black か白）を選ぶ。
 */
const primaryShade = { light: 7, dark: 4 } as const;

/**
 * 背景と線を部品に当てる CSS のクラス（surfaces.css）。Mantine の部品の CSS は Paper の背景や枠の色を灰色の番号で
 * 直接書いているので、テーマの classNames でクラスを足し、背景と線のトークンの CSS 変数で上書きする。
 * surfaces.css は Mantine の CSS より後のレイヤーに置くので、部品に書いた bg などの指定はそのまま勝つ。
 */
const surfaceClass = { app: "kd-surface-app", panel: "kd-surface-panel", raised: "kd-surface-raised" } as const;

/**
 * トークンから Mantine のテーマを作る（docs/decisions/0021-ui-component-library.md）。日本語は OS の日本語のフォントで、
 * コードは等幅のフォントで出す。開発ツールの密な画面なので、部品の大きさはやや小さめにそろえる。動きを減らす設定
 * （prefers-reduced-motion）のときは、Mantine の部品の動きを止める（自前の動きは motion.css で止める）。
 *
 * 区切りは 0028 の決まりのとおり、枠でなく背景の明るさの差と薄い線で出す。ヘッダーと左のメニューは奥の背景のままにし、
 * 線を薄くする。Paper と Card はパネルの背景に、モーダルとポップオーバーは浮かぶものの背景にする。
 */
export function themeFromTokens(tokens: DesignTokens): MantineThemeOverride {
  return createTheme({
    colors: colorsFromTokens(tokens),
    primaryColor: "accent" satisfies ColorRole,
    primaryShade,
    autoContrast: true,
    black: tokens.base.gray[9],
    fontFamily: tokens.font.body,
    fontFamilyMonospace: tokens.font.monospace,
    headings: { fontWeight: tokens.font.headingWeight },
    defaultRadius: tokens.radius.defaultRadius,
    radius: tokens.radius.scale,
    respectReducedMotion: true,
    components: {
      Button: { defaultProps: { size: "xs" } },
      ActionIcon: { defaultProps: { variant: "subtle" } },
      Table: { defaultProps: { verticalSpacing: 4, horizontalSpacing: "sm" }, classNames: { table: "kd-table" } },
      AppShell: {
        classNames: { root: "kd-shell", header: surfaceClass.app, navbar: surfaceClass.app },
      },
      Paper: { classNames: { root: surfaceClass.panel } },
      Card: { classNames: { root: surfaceClass.panel } },
      Modal: { classNames: { content: surfaceClass.raised, header: surfaceClass.raised } },
      Drawer: { classNames: { content: surfaceClass.raised, header: surfaceClass.raised } },
      Popover: { classNames: { dropdown: surfaceClass.raised } },
      Menu: { classNames: { dropdown: surfaceClass.raised } },
      Combobox: { classNames: { dropdown: surfaceClass.raised } },
    },
    other: { tokens },
  });
}

/** 背景と線のトークンの CSS 変数。画面の色（明るい・暗い）ごとに出す。 */
function surfaceVariables(s: SurfaceTokens): Record<string, string> {
  return {
    "--kd-surface-app": s.app,
    "--kd-surface-panel": s.panel,
    "--kd-surface-raised": s.raised,
    "--kd-line": s.line,
    "--kd-line-strong": s.lineStrong,
    // Mantine のページの背景と、default の部品（ボタン、SegmentedControl など）の縁を、トークンに合わせる。
    "--mantine-color-body": "var(--kd-surface-app)",
    "--mantine-color-default-border": "var(--kd-line)",
  };
}

/**
 * ソースの語の種類ごとの CSS 変数（--kd-syntax-<種類> が色、--kd-syntax-<種類>-style が font-style）。
 * ステップのページなどのソース（SourcePane）が使う。読む画面のエディタは、同じ色を Monaco のテーマにする（editorTheme.ts）。
 */
export function syntaxVariables(scheme: SyntaxScheme): Record<string, string> {
  return Object.fromEntries(
    syntaxKinds.flatMap((k) => [
      [`--kd-syntax-${k}`, scheme[k].color],
      [`--kd-syntax-${k}-style`, scheme[k].italic ? "italic" : "normal"],
    ]),
  );
}

/** 暗い色の画面で、淡い色（light の形の部品と、行の薄い背景）に重ねる塗りの色の不透明度。 */
export const darkTint = { light: 0.14, lightHover: 0.22, outlineHover: 0.06 } as const;

/**
 * 暗い色の画面の、色の役割1つ分の CSS 変数。Mantine のデフォルトは、淡い色（-light）を 9 番の色を暗くして作るので、
 * 柔らかい色の並びではパネルより暗い濁った色になる（今の行の背景が濃いオレンジに見えたのもこのため）。ここでは
 * 塗りと同じ 4 番の色を薄く重ねる半透明の色にし、どの背景の上でも同じ薄さに見えるようにする。淡い色の上の文字は
 * 2 番、枠線は 4 番にする。
 */
export function darkRoleVariables(role: ColorRole, shades: MantineColorsTuple): Record<string, string> {
  const base = shades[primaryShade.dark];
  return {
    [`--mantine-color-${role}-light`]: withAlpha(base, darkTint.light),
    [`--mantine-color-${role}-light-hover`]: withAlpha(base, darkTint.lightHover),
    [`--mantine-color-${role}-light-color`]: `var(--mantine-color-${role}-2)`,
    [`--mantine-color-${role}-outline`]: `var(--mantine-color-${role}-${primaryShade.dark})`,
    [`--mantine-color-${role}-outline-hover`]: withAlpha(base, darkTint.outlineHover),
  };
}

/**
 * CSS（motion.css、surfaces.css）と Mantine が使う、トークンの CSS 変数。色の役割の CSS 変数は Mantine が作り、
 * ここでは暗い色の画面の淡い色だけを上書きする（darkRoleVariables）。線を流れる点の時間（motion.flowDot）は SVG の
 * 属性に渡すので、PassingEdge がトークンから直接読む。
 */
export function cssVariablesFromTokens(tokens: DesignTokens): ConvertCSSVariablesInput {
  const roles = colorRoles.map((role) => darkRoleVariables(role, tokens.colors[role]));
  return {
    variables: {
      "--kd-motion-transition": tokens.motion.transition,
      "--kd-motion-glow": tokens.motion.glow,
      "--kd-motion-recording-pulse": tokens.motion.recordingPulse,
    },
    light: { ...surfaceVariables(tokens.surface.light), ...syntaxVariables(tokens.syntax.light) },
    dark: {
      ...surfaceVariables(tokens.surface.dark),
      ...syntaxVariables(tokens.syntax.dark),
      // default のボタンは、パネルの上で見分けられるよう、浮かぶものの背景にする。
      "--mantine-color-default": "var(--kd-surface-raised)",
      "--mantine-color-default-hover": "var(--mantine-color-dark-4)",
      ...Object.assign({}, ...roles),
    },
  };
}

/** MantineProvider に渡す CSS 変数の作り方。テーマに入れたトークンから作るので、テーマと食い違わない。 */
export const cssVariablesResolver: CSSVariablesResolver = (t) => cssVariablesFromTokens(t.other.tokens);
