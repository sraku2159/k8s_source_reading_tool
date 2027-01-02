// 2つの中身を行ごとに比べ、同じ行の組を求める（画面を持たない部分）。書き換えた行の色（read/lineChanges.ts）と、行番号の対応
// （lineMap.ts）が使う。
import { splitLines } from "./source";

/** 一度に比べる範囲の行の数の積の上限。これを超える範囲は、分けて比べる（splitByUniqueLines）。 */
const maxCompareCells = 4_000_000;

/** 一致した行の組（a と b の、比べた範囲の中での番号、0 から）。番号の小さい順。 */
export type Match = readonly [number, number];

/** a と b の行の並びが一番長く一致する組を返す。範囲が大きいときは分けて比べるので、一番長いとは限らない。 */
function matchLines(a: readonly string[], b: readonly string[]): Match[] {
  return a.length * b.length <= maxCompareCells ? longestMatch(a, b) : splitByUniqueLines(a, b);
}

/**
 * a と b のどちらにも1回だけ出る行で範囲を分け、あいだをそれぞれ比べる。そのような行がなければ一致なしにする。
 */
function splitByUniqueLines(a: readonly string[], b: readonly string[]): Match[] {
  const inB = uniqueLines(b);
  const common = [...uniqueLines(a)].flatMap(([line, i]): Match[] => {
    const j = inB.get(line);
    return j === undefined ? [] : [[i, j]];
  });
  const anchors = longestIncreasing(common);
  if (anchors.length === 0) {
    return [];
  }
  const matches: Match[] = [];
  let from: Match = [0, 0];
  for (const [i, j] of [...anchors, [a.length, b.length] as const]) {
    const [i0, j0] = from;
    for (const [x, y] of matchLines(a.slice(i0, i), b.slice(j0, j))) {
      matches.push([i0 + x, j0 + y]);
    }
    if (i < a.length) {
      matches.push([i, j]);
    }
    from = [i + 1, j + 1];
  }
  return matches;
}

/** 1回だけ出る行と、その番号。番号の小さい順。 */
function uniqueLines(lines: readonly string[]): Map<string, number> {
  const count = new Map<string, number>();
  for (const line of lines) {
    count.set(line, (count.get(line) ?? 0) + 1);
  }
  return new Map(lines.map((line, i) => [line, i] as const).filter(([line]) => count.get(line) === 1));
}

/** 1つ目の番号の順に並んだ組から、2つ目の番号も増えていく一番長い並びを選ぶ。 */
function longestIncreasing(pairs: readonly Match[]): Match[] {
  // ends[k] は、長さ k + 1 の並びのうち、終わりの2つ目の番号が一番小さいものの、終わりの組の番号。
  const ends: number[] = [];
  const previous: number[] = [];
  pairs.forEach(([, j], n) => {
    let low = 0;
    let high = ends.length;
    while (low < high) {
      const mid = (low + high) >> 1;
      if (pairs[ends[mid]][1] < j) {
        low = mid + 1;
      } else {
        high = mid;
      }
    }
    previous.push(low > 0 ? ends[low - 1] : -1);
    ends[low] = n;
  });
  const chosen: Match[] = [];
  for (let n = ends.at(-1) ?? -1; n >= 0; n = previous[n]) {
    chosen.push(pairs[n]);
  }
  return chosen.reverse();
}

/** a と b の最長共通部分列の組。 */
function longestMatch(a: readonly string[], b: readonly string[]): Match[] {
  const n = a.length;
  const m = b.length;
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

/** 2つの中身の行の並びの比べた結果。 */
export interface LineDiff {
  /** 前から続く同じ行の数。比べた範囲は、その次の行から。 */
  start: number;
  /** 比べた範囲の、前の中身と後の中身の行の数。このあとの行は、終わりまで同じ。 */
  lenBefore: number;
  lenAfter: number;
  /** 比べた範囲の中で一致した行の組。 */
  matched: readonly Match[];
  /** 前の中身と後の中身の行の数。 */
  totalBefore: number;
  totalAfter: number;
}

/**
 * before から after への行の違いを求める。前と後ろの同じ行を除いた範囲で、行の並びが一番長く一致するように比べる。
 */
export function diffLines(before: string, after: string): LineDiff {
  const a = splitLines(before);
  const b = splitLines(after);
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
  return {
    start,
    lenBefore: endA - start,
    lenAfter: endB - start,
    matched: matchLines(a.slice(start, endA), b.slice(start, endB)),
    totalBefore: a.length,
    totalAfter: b.length,
  };
}
