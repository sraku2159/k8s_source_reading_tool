import { parseColor, toHexWithAlpha } from "./color";
import { syntaxKinds, type SyntaxScheme } from "./syntax";
import type { DesignTokens } from "./tokens";

/**
 * Monaco Editor のテーマの中身。monaco.editor.IStandaloneThemeData と同じ形にする。Monaco を読まずに作れるよう、
 * 型はここで書く（Monaco は送信のページを開いたときに分けて読むので、本体の JS に入れない）。
 */
export type EditorThemeData = {
  base: "vs" | "vs-dark";
  inherit: true;
  rules: EditorTokenRule[];
  colors: Record<string, string>;
};

/** Monaco のテーマの、語の種類1つ分の色（monaco.editor.ITokenThemeRule と同じ形）。色は # を付けずに書く。 */
export type EditorTokenRule = { token: string; foreground: string; fontStyle: string };

/**
 * 語の種類ごとの色を、Monaco のテーマの rules にする。token は語の種類の名前で、Monaco の Go の色付け（Monarch）の
 * keyword、comment、string、number と、読む画面が渡す semantic tokens（legend は syntaxKinds）の両方に当たる。
 * gopls が答える前も後も、キーワードや文字列の色は変わらない。
 */
export function syntaxRules(scheme: SyntaxScheme): EditorTokenRule[] {
  return syntaxKinds.map((k) => ({
    token: k,
    foreground: scheme[k].color.replace(/^#/, ""),
    fontStyle: scheme[k].italic ? "italic" : "",
  }));
}

/** Monaco に登録するテーマ1つ。name は tokens.editor の名前。 */
export type EditorTheme = { name: string; data: EditorThemeData };

/** Monaco の色は `#rrggbbaa` で書く。color を不透明度 a にする。 */
const alpha = (color: string, a: number) => toHexWithAlpha({ ...parseColor(color), a });

/**
 * トークンから Monaco のテーマ（明るい色と暗い色）を作る。エディタの背景はパネルの背景にし、今の行は浮かぶものの
 * 背景で一歩だけ持ち上げる（枠は付けない）。行番号は薄い文字にし、今の行の行番号だけ少しはっきりさせる。
 * 選んだ範囲とカーソルは accent の色にする。語の色分け（rules）は syntaxRules で、トークンの syntax から作る。
 */
export function editorThemesFromTokens(tokens: DesignTokens): EditorTheme[] {
  const { base, surface, colors } = tokens;
  const accent = colors.accent;
  const schemes = [
    {
      name: tokens.editor.light,
      monacoBase: "vs",
      s: surface.light,
      text: base.gray[9],
      gutter: base.gray[5],
      gutterActive: base.gray[7],
      accent: accent[7],
      syntax: tokens.syntax.light,
    },
    {
      name: tokens.editor.dark,
      monacoBase: "vs-dark",
      s: surface.dark,
      text: base.dark[0],
      gutter: base.dark[3],
      gutterActive: base.dark[1],
      accent: accent[4],
      syntax: tokens.syntax.dark,
    },
  ] as const;
  return schemes.map((x) => ({
    name: x.name,
    data: {
      base: x.monacoBase,
      inherit: true,
      rules: syntaxRules(x.syntax),
      colors: {
        "editor.background": x.s.panel,
        "editor.foreground": x.text,
        "editorGutter.background": x.s.panel,
        "editorLineNumber.foreground": x.gutter,
        "editorLineNumber.activeForeground": x.gutterActive,
        "editor.lineHighlightBackground": x.s.raised,
        "editor.lineHighlightBorder": "#00000000",
        "editorCursor.foreground": x.accent,
        "editor.selectionBackground": alpha(x.accent, 0.3),
        "editor.inactiveSelectionBackground": alpha(x.accent, 0.15),
        "editorIndentGuide.background1": x.s.line,
        "editorIndentGuide.activeBackground1": x.s.lineStrong,
        "editorWidget.background": x.s.raised,
        "editorWidget.border": x.s.line,
        "editorHoverWidget.background": x.s.raised,
        "editorHoverWidget.border": x.s.line,
        "editorSuggestWidget.background": x.s.raised,
        "editorSuggestWidget.border": x.s.line,
        "editorSuggestWidget.selectedBackground": alpha(x.accent, 0.2),
        "scrollbarSlider.background": alpha(x.text, 0.12),
        "scrollbarSlider.hoverBackground": alpha(x.text, 0.2),
        "scrollbarSlider.activeBackground": alpha(x.text, 0.28),
        focusBorder: alpha(x.accent, 0.6),
      },
    },
  }));
}
