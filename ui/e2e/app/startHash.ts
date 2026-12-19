// テスト用の入口で、最初に出すページを URL のハッシュの形で決める（ルートはハッシュに持つ。main.tsx）。
// ハッシュがあればそのまま使う（ページを読み込み直したとき、今のページに留まる）。なければ ?route= のページ、
// それもなければデータの送信のページにする。

/** 始めるページを ?route= で選ばなかったときのページ。 */
export const defaultRoute = "/submit";

/** URL の search（?route=...）と hash から、最初のハッシュ（#/...）を返す。 */
export function startHash(search: string, hash: string): string {
  if (hash !== "") {
    return hash;
  }
  return `#${new URLSearchParams(search).get("route") ?? defaultRoute}`;
}
