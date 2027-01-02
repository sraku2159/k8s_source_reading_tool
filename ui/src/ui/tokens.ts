import type { MantineColorsTuple, MantineRadius, MantineRadiusValues } from "@mantine/core";
import { grayRamp, oklchToHex, rampFromColor } from "./color";
import { defaultSyntaxBases, syntaxSchemes, type SyntaxSchemes } from "./syntax";

/*
 * デザインのトークン。画面の色、角の丸み、フォント、動きの時間を、1つの値（DesignTokens）にまとめる。
 *
 * - 部品は色相の名前（red や orange）を使わず、意味で名付けた色の役割（danger、flow など）だけを使う。
 *   役割の名前は Mantine の色の名前として登録するので（theme.ts）、`color="danger"` や
 *   `var(--mantine-color-flow-filled)` のように書ける。色相の名前を書くと型の検査でエラーになる。
 * - テーマは DesignTokens の値1つで決まる。defaultTokens がデフォルトの見た目で、別のテーマは別の DesignTokens の値を作り、
 *   themeFromTokens（theme.ts）に渡す。
 * - 役割を足すときは、colorRoles に名前を、colorRoleDescriptions にその説明を、defaultTokens.colors にその色
 *   （10 個の色の並び）を足す。型の検査が、説明や色のない役割と、役割にない色の名前を見つける。
 * - 画面の決まりは docs/decisions/0028-ui-design-rules.md に従う。背景は灰色の濃淡で作り、強い色は accent の1色だけ
 *   にする。区切りは太い枠でなく、背景の明るさの差（surface）と薄い1px の線で出す。
 * - 部品の一覧は /dev/components で見る。同じ部品を明るい色と暗い色で並べるので、トークンやテーマを変えたら
 *   ここで見え方を確かめる（ナビには出さない開発者向けのページ）。
 *
 * このファイルは値だけを持ち、React に依存しない。
 */

/** 部品が使う色の役割。名前は見た目の色ではなく、画面で何を表すかで付ける。意味は colorRoleDescriptions に書く。 */
export const colorRoles = [
  "accent",
  "info",
  "success",
  "danger",
  "warning",
  "recording",
  "highlight",
  "flow",
  "flowTrail",
  "breakpoint",
  "mismatch",
  "edited",
  "restart",
  "snapshot",
  "tag",
  "progress",
  "stopping",
  "neutral",
] as const;

/** 色の役割の名前。 */
export type ColorRole = (typeof colorRoles)[number];

/** 色の役割ごとの、何を表すかの説明。部品の一覧のページ（/dev/components）にも出す。 */
export const colorRoleDescriptions: Readonly<Record<ColorRole, string>> = {
  accent: "主な操作とリンクの色（Mantine の primaryColor）。選んでいる行やトークンの背景にも使う。",
  info: "知らせるだけの情報（workqueue のまとまり、記録中の通知、初期化中のコンポーネント）。",
  success: "うまくいったこと（記録の完了、操作の完了、動いているコンポーネント）。",
  danger: "失敗と、消すなどの取り消せない操作。",
  warning: "注意を促す通知（反映できなかった変更、同期できない YAML など）。",
  recording: "トレースを記録している最中を示すバッジと、明滅する点。",
  highlight: "見てほしい行の背景（ソースの指した行、比べて違いのある行）。",
  flow: "処理が今通っているところ（全体図のノードの光、線を流れる点、通った線、止まっているブレークポイント）。",
  flowTrail: "処理が直前に通ったところ（全体図のノードの背景）。",
  breakpoint: "コードの行番号の左に出す、ブレークポイントの丸。",
  mismatch: "指定や相手と値が違うこと（反映されていない設定、数が違うトレースの比較）。",
  edited: "読む画面で、コミットのソースから書き換えた行と、行を消した所。",
  restart: "トレースの並びの中の、コンポーネントを起動し直したところ。",
  snapshot: "トレースの並びの中の、スナップショットを取ったところ。",
  tag: "項目に付け足す性質のラベル（繰り返し、この関数を呼んだ goroutine）。",
  progress: "ビルド中のコンポーネント。",
  stopping: "止めている最中のコンポーネント。",
  neutral:
    "目立たせない部品（関係しないステップ、開閉のボタン、薄い背景のパネル、処理が通っていない線、止まっているコンポーネント）。",
};

/**
 * 画面の灰色の並び。Mantine は明るい色の画面で gray を、暗い色の画面で dark を、文字、入力の枠、hover の背景などに
 * 使う。明るい色の画面の文字は gray の 9 番（theme.black）、薄い文字（dimmed）は 6 番。暗い色の画面の文字は
 * dark の 0 番、薄い文字は 2 番、入力の枠は 4 番。
 */
export type BaseColors = { gray: MantineColorsTuple; dark: MantineColorsTuple };

/**
 * 画面の背景の明るさと線の色（CSS の色）。区切りを枠でなく背景の明るさの差で出すため、奥の背景、パネル、浮かぶものの
 * 3つの明るさを持つ（docs/decisions/0028-ui-design-rules.md の「区切り」）。theme.ts の cssVariablesFromTokens が
 * --kd-surface-app などの CSS 変数にし、Mantine の背景と枠の CSS 変数もこれに合わせる。
 */
export type SurfaceTokens = {
  /** 画面のいちばん奥の背景（ページ、ヘッダー、左のメニュー）。 */
  app: string;
  /** パネルの背景（Paper、Card、エディタ）。 */
  panel: string;
  /** 浮かぶものの背景（モーダル、ポップオーバー）と、パネルの上で少し持ち上げるもの（今の行、default のボタン）。 */
  raised: string;
  /** パネルの縁、パネルとパネルの間、表の行の間の薄い1px の線。 */
  line: string;
  /** 入力の枠など、線より少しはっきりさせたい線。 */
  lineStrong: string;
};

/** 画面の色（明るい・暗い）ごとの背景と線。 */
export type SurfaceSchemes = { light: SurfaceTokens; dark: SurfaceTokens };

/**
 * 動きの時間（CSS の時間の値）。motion.css と、全体図の線を流れる点（PassingEdge）が使う。
 * 動きを減らす設定のときは、motion.css と PassingEdge が動きそのものを止める。
 */
export type MotionTokens = {
  /** 色が替わるときと、ページを移るときの切り替えの時間。 */
  transition: string;
  /** 処理が今通っているノードが1回光る時間。 */
  glow: string;
  /** 記録中の点が1回明滅する時間。 */
  recordingPulse: string;
  /** 点が線を1回流れきる時間。 */
  flowDot: string;
};

/**
 * Monaco Editor のテーマの名前。画面の色（明るい・暗い）ごとに選ぶ。テーマの中身（背景、今の行、行番号の色）は
 * トークンから作り（editorTheme.ts）、エディタを読み込んだときに Monaco に登録する。
 */
export type EditorTokens = { light: string; dark: string };

/** フォント。 */
export type FontTokens = { body: string; monospace: string; headingWeight: string };

/** 角の丸み。defaultRadius は radius を指定しない部品の丸み、scale は xs から xl までの値。 */
export type RadiusTokens = { defaultRadius: MantineRadius; scale: MantineRadiusValues };

/** テーマ1つ分の値。 */
export type DesignTokens = {
  colors: Readonly<Record<ColorRole, MantineColorsTuple>>;
  base: BaseColors;
  surface: SurfaceSchemes;
  radius: RadiusTokens;
  font: FontTokens;
  motion: MotionTokens;
  editor: EditorTokens;
  /** ソースの語の種類ごとの色（syntax.ts）。 */
  syntax: SyntaxSchemes;
};

/*
 * デフォルトのテーマ: 柔らかい暗い灰色の背景に、彩度を落とした柔らかい色を合わせる。
 *
 * 灰色は OKLCH の色相 265（青みの灰色）に、ごくわずかな鮮やかさ（暗い色で 0.010、明るい色で 0.005）を付ける。
 * accent の青紫と同じ向きの色相にして、背景と accent がなじむようにする。鮮やかさは、灰色に見える範囲に抑える。
 * 純粋な灰色（鮮やかさ 0）より少し冷たく見え、Zed や Linear の暗い画面に近い。
 *
 * 暗い色の画面の明るさ（OKLCH の L）: 奥の背景 0.232（#1b1d22）、パネル 0.268、浮かぶもの 0.305、線 0.335。
 * 1つずつ 0.03 ほど明るくし、差は見えるが目立ちすぎないようにする。明るい色の画面は 0028 の決まりのとおり、
 * 外へ行くほど少し暗くする（奥の背景 0.99、パネル 0.97、浮かぶもの 0.95）。
 *
 * 色調（tones.ts）は、この灰色の色相と鮮やかさだけを替える。明るさの並びと色の役割の色は、どの色調でも同じにする。
 */

/**
 * 背景と線の灰色の色合い。hue は OKLCH の色相（度）、darkChroma と lightChroma は暗い色と明るい色の画面の
 * 灰色の鮮やかさ。鮮やかさは灰色に見える範囲（0.015 ほどまで）にする。
 */
export type GrayTint = { hue: number; darkChroma: number; lightChroma: number };

/** デフォルトの灰色: 青みの灰色。 */
export const defaultGrayTint: GrayTint = { hue: 265, darkChroma: 0.01, lightChroma: 0.005 };

/** 暗い色の画面の灰色の明るさ。7 番を奥の背景、6 番をパネル、5 番を浮かぶものにする（Mantine の部品の CSS もこの番号を使う）。 */
const darkLightness = [0.9, 0.8, 0.69, 0.55, 0.375, 0.305, 0.268, 0.232, 0.2, 0.17] as const;

/** 明るい色の画面の灰色の明るさ。9 番が文字、6 番が薄い文字。 */
const lightLightness = [0.975, 0.955, 0.93, 0.905, 0.86, 0.72, 0.51, 0.43, 0.32, 0.22] as const;

/**
 * 色の役割の基準の色。どれも彩度を落とした柔らかい色にする。10 個の色の並びは rampFromColor が、この色の色相と
 * 鮮やかさから作る（明るさの並びはどの役割も同じ）。
 */
export const defaultRoleBases: Readonly<Record<ColorRole, string>> = {
  accent: "#8a9cf0", // 柔らかい青紫
  info: "#7fb2e5", // 柔らかい青
  success: "#86c79a", // 柔らかい緑
  danger: "#e58a8a", // 柔らかい赤
  warning: "#dcb36a", // 柔らかい琥珀色
  recording: "#e0a86a", // 柔らかい琥珀色（warning より少し赤寄り）
  highlight: "#d9c27a", // 柔らかい黄色。今の行の背景は、この色をごく薄く重ねる（theme.ts）
  flow: "#eaa07c", // 柔らかいピーチ
  flowTrail: "#dcc08a", // ピーチより薄い黄色
  breakpoint: "#e5707a", // はっきりした赤（danger より濃い）
  mismatch: "#e39a6e", // 柔らかいオレンジ
  edited: "#9cc77e", // 柔らかい黄緑
  restart: "#e0937a", // 柔らかいコーラル
  snapshot: "#6fc2b8", // 柔らかい青緑
  tag: "#c39be0", // 柔らかい紫
  progress: "#d8b46a", // 柔らかい琥珀色
  stopping: "#b79ad8", // 柔らかい藤色
  neutral: "#9096a0", // 灰色
};

const roleColors = Object.fromEntries(
  colorRoles.map((role) => [role, rampFromColor(defaultRoleBases[role])]),
) as Record<ColorRole, MantineColorsTuple>;

/** 灰色の色合いと、Monaco のテーマの名前から、テーマ1つ分のトークンを作る。灰色のほかは、どの色調でも同じ値にする。 */
export function tokensFromGrayTint(tint: GrayTint, editor: EditorTokens): DesignTokens {
  const darkGrays = grayRamp(darkLightness, tint.hue, tint.darkChroma);
  const lightGrays = grayRamp(lightLightness, tint.hue, tint.lightChroma);
  const gray = (l: number, c: number) => oklchToHex({ l, c, h: tint.hue });
  const surface: SurfaceSchemes = {
    light: {
      app: gray(0.99, tint.lightChroma * 0.6),
      panel: gray(0.97, tint.lightChroma),
      raised: gray(0.95, tint.lightChroma),
      line: gray(0.915, tint.lightChroma),
      lineStrong: lightGrays[4],
    },
    dark: {
      app: darkGrays[7],
      panel: darkGrays[6],
      raised: darkGrays[5],
      line: gray(0.335, tint.darkChroma),
      lineStrong: darkGrays[4],
    },
  };
  return {
    colors: roleColors,
    base: { gray: lightGrays, dark: darkGrays },
    surface,
    radius: { defaultRadius: "md", scale: { xs: "4px", sm: "6px", md: "8px", lg: "12px", xl: "16px" } },
    font: {
      body: 'system-ui, -apple-system, "Hiragino Sans", "Hiragino Kaku Gothic ProN", "Noto Sans JP", "Yu Gothic UI", sans-serif',
      monospace: 'ui-monospace, "SF Mono", Menlo, Consolas, "Liberation Mono", monospace',
      headingWeight: "650",
    },
    motion: { transition: "150ms", glow: "2.2s", recordingPulse: "1.8s", flowDot: "1.8s" },
    editor,
    syntax: syntaxSchemes(defaultSyntaxBases, {
      light: [surface.light.panel, surface.light.raised],
      dark: [surface.dark.panel, surface.dark.raised],
    }),
  };
}

/** デフォルトのトークン。 */
export const defaultTokens: DesignTokens = tokensFromGrayTint(defaultGrayTint, {
  light: "kaidoku-light",
  dark: "kaidoku-dark",
});
