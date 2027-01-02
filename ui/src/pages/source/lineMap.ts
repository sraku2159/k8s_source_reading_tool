// 中身の違う2つのソースの、行番号の対応（画面を持たない部分）。
import { diffLines } from "./lineDiff";
import { splitLines } from "./source";

/** 前の中身の行番号と、後の中身の行番号の対応（どちらも 1 から）。対応する行がなければ undefined。 */
export interface LineMap {
  /** 前の中身の行に対応する、後の中身の行。 */
  forward: (line: number) => number | undefined;
  /** 後の中身の行に対応する、前の中身の行。 */
  backward: (line: number) => number | undefined;
  /** 2つの中身が同じで、どの行も同じ番号になるか。 */
  same: boolean;
}

const sameLines: LineMap = { forward: (line) => line, backward: (line) => line, same: true };

/**
 * before の行と after の行の対応を求める。同じ中身の行だけを、並びの順を保って対応させる（diffLines）。中身を変えた行、足した行、
 * 消した行には対応がない。return err のように同じ中身の行はいくつもの関数にあるので、2つの行を囲む宣言（declarationAt）が
 * 違えば対応させない。
 */
export function lineMap(before: string, after: string): LineMap {
  if (before === after) {
    return sameLines;
  }
  const { start, lenBefore, lenAfter, matched, totalBefore, totalAfter } = diffLines(before, after);
  if (totalBefore === totalAfter && start === totalAfter) {
    // 最後の改行だけが違う。
    return sameLines;
  }
  const a = splitLines(before);
  const b = splitLines(after);
  const toAfter = new Map(matched.map(([i, j]) => [start + i + 1, start + j + 1]));
  const toBefore = new Map(matched.map(([i, j]) => [start + j + 1, start + i + 1]));
  // 比べた範囲より前は同じ番号、後ろは行の数の差だけずれる。
  const move = (line: number, compared: number, total: number, shift: number, inside: ReadonlyMap<number, number>) => {
    if (line < 1 || line > total) {
      return undefined;
    }
    if (line <= start) {
      return line;
    }
    return line > start + compared ? line + shift : inside.get(line);
  };
  return {
    forward: (line) => {
      const to = move(line, lenBefore, totalBefore, totalAfter - totalBefore, toAfter);
      return to !== undefined && declarationAt(a, line) === declarationAt(b, to) ? to : undefined;
    },
    backward: (line) => {
      const to = move(line, lenAfter, totalAfter, totalBefore - totalAfter, toBefore);
      return to !== undefined && declarationAt(b, line) === declarationAt(a, to) ? to : undefined;
    },
    same: false,
  };
}

/**
 * Go のソース lines の行 line（1 から）を囲む、ファイルの一番外側の宣言。関数ならレシーバーの型と名前（引数は変わりうるので
 * 含めない）、ほかの宣言ならその最初の行、宣言より前なら空。gofmt をかけたソースでは、宣言の最初の行だけが行の先頭から始まる。
 */
function declarationAt(lines: readonly string[], line: number): string {
  for (let i = line - 1; i >= 0; i--) {
    const text = lines[i];
    const fn = /^func\s+(?:\(\s*(?:\w+\s+)?\*?(\w+)[^)]*\)\s*)?(\w+)/.exec(text);
    if (fn) {
      return `func ${fn[1] ?? ""}.${fn[2]}`;
    }
    if (/^(?:var|const|type|import|package)\b/.test(text)) {
      return text;
    }
  }
  return "";
}
