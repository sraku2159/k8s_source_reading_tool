/**
 * 絞り込みの文字列 query が、texts のどれかに部分一致するか。大文字と小文字は区別せず、前後の空白は無視する。
 * query が空なら、何にでも一致する。
 */
export function matchesQuery(query: string, texts: readonly string[]): boolean {
  const q = query.trim().toLowerCase();
  return q === "" || texts.some((t) => t.toLowerCase().includes(q));
}
