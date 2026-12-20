import type { TablerIcon } from "@tabler/icons-react";

/** アイコンの大きさ（px）。button は Mantine の sm の文字に、small はバッジと compact のボタンの xs の文字に合わせる。 */
const glyphSizes = { button: 16, small: 12 } as const;

/**
 * ボタン、バッジ、空の画面の文字の前に置くアイコン。飾りなので読み上げない（ボタンの名前は文字のまま）。
 * 線の太さはメニューのアイコンと同じ 1.6 にそろえる。
 */
export function Glyph({ icon: Icon, size = "button" }: { icon: TablerIcon; size?: keyof typeof glyphSizes }) {
  return <Icon size={glyphSizes[size]} stroke={1.6} aria-hidden />;
}
