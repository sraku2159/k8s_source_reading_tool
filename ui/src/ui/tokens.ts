import { DEFAULT_THEME, type MantineColorsTuple, type MantineRadius, type MantineRadiusValues } from "@mantine/core";

/*
 * デザインのトークン。画面の色、角の丸み、フォント、動きの時間を、1つの値（DesignTokens）にまとめる。
 *
 * - 部品は色相の名前（red や orange）を使わず、意味で名付けた色の役割（danger、flow など）だけを使う。
 *   役割の名前は Mantine の色の名前として登録するので（theme.ts）、`color="danger"` や
 *   `var(--mantine-color-flow-filled)` のように書ける。色相の名前を書くと型の検査で誤りになる。
 * - テーマは DesignTokens の値1つで決まる。defaultTokens が今の見た目で、別のテーマは別の DesignTokens の値を作り、
 *   themeFromTokens（theme.ts）に渡す。
 * - 役割を足すときは、colorRoles に名前を、colorRoleDescriptions にその説明を、defaultTokens.colors にその色
 *   （10 個の色の並び）を足す。型の検査が、説明や色のない役割と、役割にない色の名前を見つける。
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
  "mismatch",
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
  info: "知らせるだけの情報（workqueue のまとまり、記録中の知らせ、初期化中のコンポーネント）。",
  success: "うまくいったこと（記録の完了、操作の完了、動いているコンポーネント）。",
  danger: "失敗と、消すなどの取り消せない操作。",
  warning: "注意を促す知らせ（反映できなかった変更、同期できない YAML など）。",
  recording: "トレースを記録している最中を示すバッジと、明滅する点。",
  highlight: "見てほしい行の背景（ソースの指した行、比べて違いのある行）。",
  flow: "処理が今通っているところ（全体図のノードの光、線を流れる点、通った線、止まっているブレークポイント）。",
  flowTrail: "処理が直前に通ったところ（全体図のノードの背景）。",
  mismatch: "指定や相手と値が違うこと（反映されていない設定、数が違うトレースの比較）。",
  restart: "トレースの並びの中の、コンポーネントを起動し直したところ。",
  snapshot: "トレースの並びの中の、スナップショットを取ったところ。",
  tag: "項目に付け足す性質のラベル（繰り返し、この関数を呼んだ goroutine）。",
  progress: "ビルド中のコンポーネント。",
  stopping: "止めている最中のコンポーネント。",
  neutral:
    "目立たせない部品（関係しないステップ、開閉のボタン、薄い背景のパネル、処理が通っていない線、止まっているコンポーネント）。",
};

/** 画面の土台の色。Mantine は明るい色のときに gray を、暗い色のときに dark を、背景、文字、枠の色に使う。 */
export type BaseColors = { gray: MantineColorsTuple; dark: MantineColorsTuple };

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

/** Monaco Editor のテーマの名前。画面の色（明るい・暗い）ごとに選ぶ。 */
export type EditorTokens = { light: string; dark: string };

/** フォント。 */
export type FontTokens = { body: string; monospace: string; headingWeight: string };

/** 角の丸み。defaultRadius は radius を指定しない部品の丸み、scale は xs から xl までの値。 */
export type RadiusTokens = { defaultRadius: MantineRadius; scale: MantineRadiusValues };

/** テーマ1つ分の値。 */
export type DesignTokens = {
  colors: Readonly<Record<ColorRole, MantineColorsTuple>>;
  base: BaseColors;
  radius: RadiusTokens;
  font: FontTokens;
  motion: MotionTokens;
  editor: EditorTokens;
};

/** defaultTokens が引く Mantine のデフォルトの色相の名前。 */
type MantineHue = "blue" | "green" | "red" | "yellow" | "orange" | "teal" | "grape" | "gray" | "dark";

/**
 * Mantine のデフォルトの色。theme.ts の型の拡張で、色の名前の型は役割の名前だけになるので、
 * 色相の名前で引くここだけ、型を Mantine の元の色の表に戻す。
 */
const mantineColors = DEFAULT_THEME.colors as unknown as Readonly<Record<MantineHue, MantineColorsTuple>>;

/** 今の見た目のトークン。色は Mantine のデフォルトの色をそのまま使う。 */
export const defaultTokens: DesignTokens = {
  colors: {
    accent: mantineColors.blue,
    info: mantineColors.blue,
    success: mantineColors.green,
    danger: mantineColors.red,
    warning: mantineColors.yellow,
    recording: mantineColors.yellow,
    highlight: mantineColors.yellow,
    flow: mantineColors.orange,
    flowTrail: mantineColors.yellow,
    mismatch: mantineColors.orange,
    restart: mantineColors.orange,
    snapshot: mantineColors.teal,
    tag: mantineColors.grape,
    progress: mantineColors.yellow,
    stopping: mantineColors.grape,
    neutral: mantineColors.gray,
  },
  base: { gray: mantineColors.gray, dark: mantineColors.dark },
  radius: { defaultRadius: "sm", scale: DEFAULT_THEME.radius },
  font: {
    body: 'system-ui, -apple-system, "Hiragino Sans", "Hiragino Kaku Gothic ProN", "Noto Sans JP", "Yu Gothic UI", sans-serif',
    monospace: 'ui-monospace, "SF Mono", Menlo, Consolas, "Liberation Mono", monospace',
    headingWeight: "650",
  },
  motion: { transition: "200ms", glow: "2.2s", recordingPulse: "1.8s", flowDot: "1.8s" },
  editor: { light: "vs", dark: "vs-dark" },
};
