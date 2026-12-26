/**
 * コンポーネントの子のページ。to は ComponentPage からの相対の URL（"." は設定値のページ）。end は、子の URL で選んだ
 * 形にしないもの。コンポーネントのページのタブと、全体図の要約のパネルのリンクで同じ一覧を使う。
 */
export const componentPages: readonly { to: string; label: string; end?: boolean }[] = [
  { to: ".", label: "設定値", end: true },
  { to: "feature-gates", label: "feature gate" },
  { to: "source", label: "参照先" },
  { to: "code", label: "ソースコード" },
  { to: "edits", label: "書き換えのバージョン" },
  { to: "probes", label: "観測する箇所" },
  { to: "logs", label: "ログ" },
];

/** コンポーネント component の子のページ to（componentPages の to）の、ルートからの URL を返す。 */
export function componentPagePath(component: string, to: string): string {
  const base = `/components/${encodeURIComponent(component)}`;
  return to === "." ? base : `${base}/${to}`;
}
