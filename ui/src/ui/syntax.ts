import { contrastRatio, oklchToHex, toOklch } from "./color";

/*
 * ソースの語の種類ごとの色（docs/decisions/0034-source-token-colors.md）。読む画面のエディタ（editorTheme.ts）と、
 * ステップのページなどのソース（SourcePane）が同じ色を使う。種類はバックエンドの domain.SourceTokenKind と同じ。
 *
 * 色は基準の色の色相と鮮やかさを使い、明るさだけを、パネルと浮かぶものの背景の上で読める（コントラスト比が
 * minSyntaxContrast 以上になる）ところまで変えて作る。明るい色の画面では暗く、暗い色の画面では明るくする。
 * このファイルは値と純粋な関数だけを持ち、React に依存しない。
 */

/** 色を変える語の種類。並びは Monaco の semantic tokens の legend にも使う。 */
export const syntaxKinds = [
  "keyword",
  "comment",
  "string",
  "number",
  "package",
  "type",
  "typeParameter",
  "parameter",
  "localVariable",
  "packageVariable",
  "constant",
  "field",
  "function",
  "method",
  "label",
] as const;

/** 語の種類の名前。 */
export type SyntaxKind = (typeof syntaxKinds)[number];

/** 語の種類ごとの説明。部品の一覧のページ（/dev/components）と、色の見本に出す。 */
export const syntaxKindDescriptions: Readonly<Record<SyntaxKind, string>> = {
  keyword: "キーワード（func、if、return など）",
  comment: "コメント",
  string: "文字列と rune のリテラル",
  number: "数値のリテラル",
  package: "パッケージの名前",
  type: "型の名前",
  typeParameter: "型パラメータ",
  parameter: "引数、レシーバ、名前の付いた戻り値",
  localVariable: "関数の中で宣言した変数",
  packageVariable: "パッケージに宣言した変数",
  constant: "定数（true、false、nil を含む）",
  field: "構造体のフィールド",
  function: "関数",
  method: "メソッド",
  label: "ラベル",
};

/** 語の種類1つ分の見た目。color は CSS の色（#rrggbb）、italic は斜体にするか。 */
export type SyntaxStyle = { color: string; italic: boolean };

/** 画面の色（明るい・暗い）1つ分の、語の種類ごとの見た目。 */
export type SyntaxScheme = Readonly<Record<SyntaxKind, SyntaxStyle>>;

/** 画面の色（明るい・暗い）ごとの、語の種類の見た目。 */
export type SyntaxSchemes = { light: SyntaxScheme; dark: SyntaxScheme };

/** 語の種類ごとの基準の色と、斜体にするか。どれも彩度を落とした柔らかい色にする（0028 の「色」）。 */
export const defaultSyntaxBases: Readonly<Record<SyntaxKind, { base: string; italic?: boolean }>> = {
  keyword: { base: "#c39be0" }, // 柔らかい紫
  comment: { base: "#9096a0", italic: true }, // 灰色
  string: { base: "#9cc77e" }, // 柔らかい黄緑
  number: { base: "#e39a6e" }, // 柔らかいオレンジ
  package: { base: "#a6b4d4" }, // 青みの灰色
  type: { base: "#6fc2b8" }, // 柔らかい青緑
  typeParameter: { base: "#6fc2b8", italic: true }, // 型と同じ色の斜体
  parameter: { base: "#e0b36a" }, // 柔らかい琥珀色
  localVariable: { base: "#e58a8a" }, // 柔らかい赤
  packageVariable: { base: "#e39ac4" }, // 柔らかいピンク
  constant: { base: "#d9c27a" }, // 柔らかい黄色
  field: { base: "#8fc7d9" }, // 柔らかい水色
  function: { base: "#7fb2e5" }, // 柔らかい青
  method: { base: "#7fb2e5" }, // 関数と同じ色
  label: { base: "#9096a0" }, // 灰色
};

/** 語の色と背景のコントラスト比の下限（WCAG の AA、本文の文字）。 */
export const minSyntaxContrast = 4.5;

/**
 * base の色相と鮮やかさのまま、明るさを start から step ずつ変え、backgrounds のどれの上でもコントラスト比が
 * minSyntaxContrast 以上になる最初の色を返す。明るさの端（0 か 1）まで変えても届かなければ、端の色を返す。
 */
export function readableShade(base: string, backgrounds: readonly string[], start: number, step: number): string {
  const { c, h } = toOklch(base);
  for (let l = start; l >= 0 && l <= 1; l += step) {
    const color = oklchToHex({ l, c, h });
    if (backgrounds.every((bg) => contrastRatio(color, bg) >= minSyntaxContrast)) {
      return color;
    }
  }
  return oklchToHex({ l: step < 0 ? 0 : 1, c, h });
}

/**
 * 語の種類の見た目を、明るい色と暗い色の画面の背景（パネルと浮かぶもの。今の行は浮かぶものの明るさになる）から作る。
 * 明るい色の画面では明るさ 0.62 から暗く、暗い色の画面では 0.72 から明るくして、読める色を探す。
 */
export function syntaxSchemes(
  bases: Readonly<Record<SyntaxKind, { base: string; italic?: boolean }>>,
  backgrounds: { light: readonly string[]; dark: readonly string[] },
): SyntaxSchemes {
  const scheme = (bg: readonly string[], start: number, step: number) =>
    Object.fromEntries(
      syntaxKinds.map((k) => [
        k,
        { color: readableShade(bases[k].base, bg, start, step), italic: bases[k].italic ?? false },
      ]),
    ) as Record<SyntaxKind, SyntaxStyle>;
  return { light: scheme(backgrounds.light, 0.62, -0.01), dark: scheme(backgrounds.dark, 0.72, 0.01) };
}
