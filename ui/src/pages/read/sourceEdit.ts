// 読む画面でソースを書き換えるときの、画面を持たない部分。

/** 書き換えたか。draft は書き換えたあとの中身で、まだ書き換えていなければ undefined。元の中身に戻したら書き換えていない。 */
export function isChanged(original: string, draft: string | undefined): boolean {
  return draft !== undefined && draft !== original;
}
