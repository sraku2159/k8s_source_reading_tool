import { normalizeQuery } from "./commands";
import type { ColorRole } from "./tokens";

/*
 * 説明を読みながら項目を選ぶ部品（DescribedPicker.tsx）の、項目の型と絞り込み。どちらも画面に依存しない純粋なコードにする。
 */

/**
 * 選べる項目1つ。value は選んだときに渡す値、label は名前、meta は名前の右に薄い文字で出す補足（型など）、badge は短い語の
 * バッジ（必須など）。description は項目の説明で、空の文字なら説明がなく、undefined ならまだ読んでいないか、読めなかった。
 */
export interface DescribedItem {
  value: string;
  label: string;
  meta?: string;
  badge?: { text: string; color: ColorRole };
  description: string | undefined;
}

/**
 * 入力した語 query で項目を絞り込む。空白で区切った語のすべてが、名前か説明に含まれる項目を残す。すべての語が名前に含まれる項目を
 * 先に並べ、そのほかは元の順に並べる。query が空なら、すべての項目を返す。
 */
export function filterDescribed(items: readonly DescribedItem[], query: string): DescribedItem[] {
  const words = normalizeQuery(query).split(/\s+/).filter(Boolean);
  const hasAll = (text: string) => words.every((w) => text.includes(w));
  const label = (i: DescribedItem) => normalizeQuery(i.label);
  const matched = items.filter((i) => hasAll(`${label(i)}\n${normalizeQuery(i.description ?? "")}`));
  return [...matched.filter((i) => hasAll(label(i))), ...matched.filter((i) => !hasAll(label(i)))];
}
