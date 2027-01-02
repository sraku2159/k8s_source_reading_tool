import type { Command } from "../../ui/commands";
import type { PaneExpansion } from "../../ui/expandedPane";
import { largerFontSize, smallerFontSize } from "./fontSize";

/**
 * 操作の一覧（Cmd+K）に足す、ソースコードの大きさを変える操作。画面いっぱいに広げる操作（広げているときは元の大きさに戻す
 * 操作）と、文字を大きくする・小さくする操作（いちばん大きいときと小さいときは片方だけ）。
 */
export function sourceSizeCommands({
  expansion,
  fontSize,
  setFontSize,
}: {
  expansion: Pick<PaneExpansion, "expanded" | "toggle">;
  fontSize: number;
  setFontSize: (size: number) => void;
}): Command[] {
  const resize = (id: string, label: string, size: number | undefined): Command[] =>
    size === undefined
      ? []
      : [
          {
            id: `source:font:${id}`,
            group: "このページ",
            label,
            keywords: ["文字の大きさ", "拡大", "縮小"],
            run: () => setFontSize(size),
          },
        ];
  return [
    {
      id: "source:expand",
      group: "このページ",
      label: expansion.expanded ? "ソースコードを元の大きさに戻す" : "ソースコードを画面いっぱいに広げる",
      keywords: ["拡大", "縮小", "全画面"],
      run: expansion.toggle,
    },
    ...resize("larger", "ソースコードの文字を大きくする", largerFontSize(fontSize)),
    ...resize("smaller", "ソースコードの文字を小さくする", smallerFontSize(fontSize)),
  ];
}
