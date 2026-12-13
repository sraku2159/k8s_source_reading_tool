/** 文字の置き換え。before の [start, end) を text にする。 */
export interface TextChange {
  start: number;
  end: number;
  text: string;
}

const isHighSurrogate = (code: number) => code >= 0xd800 && code <= 0xdbff;
const isLowSurrogate = (code: number) => code >= 0xdc00 && code <= 0xdfff;

/**
 * before を after にする1つの置き換えのうち、共通の頭と尻尾を除いた最小のもの。サロゲートペアの途中では切らない。
 * エディタの中身を全部入れ替えずに、変わった部分だけを置き換えるのに使う（カーソル、スクロール、元に戻すの履歴が残る）。
 */
export function changedRange(before: string, after: string): TextChange {
  const max = Math.min(before.length, after.length);
  let start = 0;
  while (start < max && before[start] === after[start]) {
    start++;
  }
  if (start > 0 && isHighSurrogate(before.charCodeAt(start - 1))) {
    start--;
  }
  let tail = 0;
  while (tail < max - start && before[before.length - 1 - tail] === after[after.length - 1 - tail]) {
    tail++;
  }
  if (tail > 0 && isLowSurrogate(before.charCodeAt(before.length - tail))) {
    tail--;
  }
  return { start, end: before.length - tail, text: after.slice(start, after.length - tail) };
}
