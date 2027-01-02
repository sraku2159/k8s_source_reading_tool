import type { Command } from "./commands";

/*
 * 横のパネルの大きさと、タブを選ぶ純粋な関数。読む画面とゴールのページで使う（docs/decisions/0023-goal-driven-reading.md）。
 * 開いているタブは URL のクエリ（panel）に持つので、ブラウザで戻ったときと URL を渡したときも同じタブを開く。
 */

/** 横のパネルの、はじめの大きさと、広げたときの大きさ（本文と合わせた全体に対する割合、%）。 */
export const sidePanelSizes = { normal: 35, wide: 60 } as const;

/** 横のパネルのいちばん小さい大きさ（%）。いちばん大きい大きさは sidePanelSizes.wide。 */
export const minSidePanelSize = 20;

/** 残した文字列を、横のパネルの大きさにする。変えられる範囲の数でなければ、はじめの大きさにする。 */
export function parseSidePanelSize(raw: string | null): number {
  const size = raw === null ? Number.NaN : Number(raw);
  return size >= minSidePanelSize && size <= sidePanelSizes.wide ? size : sidePanelSizes.normal;
}

/** 横のパネルを広げた大きさか。仕切りを動かして広げたときの端数を見込む。 */
export function isWide(percentage: number): boolean {
  return percentage > sidePanelSizes.wide - 1;
}

/** 開いているタブを持つ URL のクエリの名前。 */
export const panelParam = "panel";

/**
 * クエリの値を panels のどれかにする。aliases にある前の名前は今のタブに読み替え、知らない値や、ないときは panels の
 * 最初のタブにする。
 */
export function parsePanel<P extends string>(
  panels: readonly [P, ...P[]],
  value: string | null,
  aliases: Readonly<Record<string, P>> = {},
): P {
  const found = panels.find((p) => p === value);
  if (found) {
    return found;
  }
  return (value !== null && Object.hasOwn(aliases, value) ? aliases[value] : undefined) ?? panels[0];
}

/**
 * 操作の一覧（Cmd+K）に足す、横のパネルのタブを開く操作。今開いているタブ（current）は除く。id は
 * `<prefix>:panel:<タブ>` にする。
 */
export function panelCommands<P extends string>({
  prefix,
  panels,
  labels,
  current,
  select,
}: {
  prefix: string;
  panels: readonly P[];
  labels: Readonly<Record<P, string>>;
  current: P;
  select: (panel: P) => void;
}): Command[] {
  return panels
    .filter((p) => p !== current)
    .map((p): Command => ({
      id: `${prefix}:panel:${p}`,
      group: "このページ",
      label: `横のパネルで「${labels[p]}」を開く`,
      keywords: ["タブ", labels[p]],
      run: () => select(p),
    }));
}
