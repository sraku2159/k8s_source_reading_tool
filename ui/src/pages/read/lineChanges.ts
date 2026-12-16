// 読む画面で、コミットのソースから書き換えた行を求める（画面を持たない部分）。
import { splitLines } from "../source/source";

/** コミットのソースと比べて書き換えた行。行番号は書き換えたあとの中身の行（1 から）。 */
export interface LineChanges {
  /** 足した行と、中身を変えた行。 */
  changed: readonly number[];
  /**
   * 行を消した所。消した行がこの行の前にあった（行の数より1つ大きい番号なら、最後の行の後ろ）。
   * 同じ所で続けて消した行は1つにまとめる。
   */
  removedBefore: readonly number[];
}

export const noLineChanges: LineChanges = { changed: [], removedBefore: [] };

/** 比べる範囲の行の数の積の上限。これを超える大きな書き換えでは、違う範囲をまとめて書き換えた行にする。 */
const maxCompareCells = 4_000_000;

/**
 * original（コミットのソース）から current（書き換えたあとの中身）への、行ごとの違いを返す。
 * 前と後ろの同じ行を除いた範囲で、行の並びが一番長く一致するように比べ、一致しなかった current の行を書き換えた行、
 * 一致しなかった original の行の位置を行を消した所にする。
 */
export function lineChanges(original: string, current: string): LineChanges {
  const a = splitLines(original);
  const b = splitLines(current);
  // 前と後ろの同じ行は比べない（ふつうの書き換えは数行なので、ほとんどがここで済む）。
  let start = 0;
  while (start < a.length && start < b.length && a[start] === b[start]) {
    start++;
  }
  let endA = a.length;
  let endB = b.length;
  while (endA > start && endB > start && a[endA - 1] === b[endB - 1]) {
    endA--;
    endB--;
  }
  const matched = matchLines(a.slice(start, endA), b.slice(start, endB));
  return changesFrom(matched, start, endA - start, endB - start);
}

/** 一致した行の組（a と b の、比べた範囲の中での番号、0 から）。番号の小さい順。 */
type Match = readonly [number, number];

/** a と b の行の並びが一番長く一致する組を返す（最長共通部分列）。範囲が大きすぎるときは一致なしにする。 */
function matchLines(a: readonly string[], b: readonly string[]): Match[] {
  const n = a.length;
  const m = b.length;
  if (n === 0 || m === 0 || n * m > maxCompareCells) {
    return [];
  }
  // lcs[i * (m + 1) + j] は、a の i 行目以降と b の j 行目以降で一致する行の数。
  const width = m + 1;
  const lcs = new Uint32Array((n + 1) * width);
  for (let i = n - 1; i >= 0; i--) {
    for (let j = m - 1; j >= 0; j--) {
      lcs[i * width + j] =
        a[i] === b[j] ? lcs[(i + 1) * width + j + 1] + 1 : Math.max(lcs[(i + 1) * width + j], lcs[i * width + j + 1]);
    }
  }
  const matches: Match[] = [];
  let i = 0;
  let j = 0;
  while (i < n && j < m) {
    if (a[i] === b[j]) {
      matches.push([i, j]);
      i++;
      j++;
    } else if (lcs[(i + 1) * width + j] >= lcs[i * width + j + 1]) {
      i++;
    } else {
      j++;
    }
  }
  return matches;
}

/**
 * 一致した組から LineChanges を作る。start は前の同じ行の数、lenA と lenB は比べた範囲の行の数。
 * 一致した行のあいだにある b の行は書き換えた行、a の行は消した行（その位置の b の行の前を消した所にする）。
 */
function changesFrom(matched: readonly Match[], start: number, lenA: number, lenB: number): LineChanges {
  const changed: number[] = [];
  const removedBefore: number[] = [];
  let ia = 0;
  let ib = 0;
  for (const [ma, mb] of [...matched, [lenA, lenB] as const]) {
    for (let j = ib; j < mb; j++) {
      changed.push(start + j + 1);
    }
    // 消した行に代わる行を足したときは、書き換えた行の色だけで示す。
    if (ma > ia && mb === ib) {
      removedBefore.push(start + mb + 1);
    }
    ia = ma + 1;
    ib = mb + 1;
  }
  return { changed, removedBefore };
}

/** エディタの行に付ける色の種類。 */
export type LineMark = "edited" | "removedBefore" | "removedAfter";

/**
 * changes を、lineCount 行の中身のどの行にどの色を付けるかの並びにする。行を消した所は、その位置の行の上に
 * 線を引き、最後の行の後ろなら最後の行の下に引く。
 */
export function lineMarks(changes: LineChanges, lineCount: number): { line: number; mark: LineMark }[] {
  const edited = changes.changed.map((line) => ({ line, mark: "edited" as const }));
  const removed = changes.removedBefore.map((line) =>
    line > lineCount
      ? { line: Math.max(lineCount, 1), mark: "removedAfter" as const }
      : { line, mark: "removedBefore" as const },
  );
  return [...edited, ...removed];
}

/** 書き換えた行の数と行を消した所の数を、画面に出す文にする。 */
export function lineChangesSummary(changes: LineChanges): string | undefined {
  const parts = [
    changes.changed.length > 0 ? `書き換えた行 ${changes.changed.length.toString()} 行` : undefined,
    changes.removedBefore.length > 0 ? `行を消した所 ${changes.removedBefore.length.toString()} か所` : undefined,
  ].filter((p) => p !== undefined);
  return parts.length === 0 ? undefined : `コミットのソースから書き換えた所に色を付けています（${parts.join("、")}）。`;
}
