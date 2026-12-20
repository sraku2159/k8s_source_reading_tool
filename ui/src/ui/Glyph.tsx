import type { TablerIcon } from "@tabler/icons-react";
import { disclosureIcon } from "./icons";

/** アイコンの大きさ（px）。button は Mantine の sm の文字に、small はバッジと compact のボタンの xs の文字に合わせる。 */
const glyphSizes = { button: 16, small: 12 } as const;

/**
 * ボタン、バッジ、空の画面の文字の前に置くアイコン。飾りなので読み上げない（ボタンの名前は文字のまま）。
 * 線の太さはメニューのアイコンと同じ 1.6 にそろえる。
 */
export function Glyph({ icon: Icon, size = "button" }: { icon: TablerIcon; size?: keyof typeof glyphSizes }) {
  return <Icon size={glyphSizes[size]} stroke={1.6} aria-hidden />;
}

/**
 * 開閉のボタンの矢印。閉じていれば右向き、開いていれば下向き。向きは CSS で回すので、開閉のときに滑らかに回る
 * （motion.css の .kd-disclosure。動きを減らす設定では回るだけで動かない）。開いているかどうかはボタンの
 * aria-expanded で読み上げるので、矢印は読み上げない。
 */
export function DisclosureGlyph({ open, size = "button" }: { open: boolean; size?: keyof typeof glyphSizes }) {
  const Icon = disclosureIcon;
  return (
    <Icon
      size={glyphSizes[size]}
      stroke={1.6}
      aria-hidden
      className="kd-disclosure"
      data-open={open ? "true" : "false"}
    />
  );
}
