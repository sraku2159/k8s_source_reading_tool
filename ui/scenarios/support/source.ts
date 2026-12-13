// ソースコードの閲覧（コンポーネントのソースコードのページと、スタックのフレームから開くソースコード）の部品。
// 画面は src/pages/component/CodePage.tsx、src/pages/source/（SourcePane、LineDetails、FrameSource）。
import { expect, type Locator, type Page } from "@playwright/test";

/** 定義、実装、呼び出し元を引くまで待つ時間。gopls は初めて引くときに参照先のパッケージを読み込むので、数分かかる。 */
export const goplsTimeoutMs = 5 * 60_000;

/** 行を変更した PR を引くまで待つ時間（git log -L と GitHub への問い合わせ）。 */
export const lineInfoTimeoutMs = 3 * 60_000;

/** コンポーネントのソースコードのページで、file の line 行目を開く URL（CodePage の検索部分 dir、file、line と同じ形）。 */
export function codeUrl(component: string, file: string, line?: number): string {
  const i = file.lastIndexOf("/");
  const params = new URLSearchParams();
  if (i > 0) {
    params.set("dir", file.slice(0, i));
  }
  params.set("file", file);
  if (line !== undefined && line > 1) {
    params.set("line", String(line));
  }
  return `/components/${encodeURIComponent(component)}/code?${params.toString()}`;
}

/** within の中の、開いたソースコードの枠。 */
export const sourcePane = (within: Page | Locator) => within.getByRole("region", { name: "ソースコード", exact: true });

/** 枠の中の n 行目。 */
export const sourceLine = (pane: Locator, n: number) => pane.getByLabel(`${n} 行目`, { exact: true });

/** 枠の中で、開いた行（強調している行）。 */
export const currentLine = (pane: Locator) => pane.locator('li[aria-current="true"]');

/** 枠の上に出る、開いている位置（path:line）。 */
export const locationOf = (pane: Locator, path: string, line: number) =>
  pane.getByText(`${path}:${line}`, { exact: true });

/** 枠の上に出る、参照先のコミット（短い形を出し、完全なハッシュは title に持つ）。 */
export async function shownCommit(pane: Locator): Promise<string> {
  return (await pane.locator("code[title]").first().getAttribute("title")) ?? "";
}

/** 選んだ識別子と、定義、実装、呼び出し元のボタンの並び。 */
const selectionGroup = (pane: Locator) => pane.getByRole("group", { name: "選んだ識別子" });

/** n 行目の識別子 name を選ぶ。選ぶと、その行の周辺情報も出る。 */
export async function selectIdentifier(pane: Locator, n: number, name: string): Promise<void> {
  await sourceLine(pane, n).getByRole("button", { name, exact: true }).first().click();
  await expect(selectionGroup(pane)).toContainText(`${name}（${n} 行目）`);
}

/** 選んだ識別子で、定義、実装の一覧、呼び出し元のどれかを引く。 */
export async function findFromSelection(pane: Locator, action: "定義へ" | "実装の一覧" | "呼び出し元"): Promise<void> {
  await selectionGroup(pane).getByRole("button", { name: action, exact: true }).click();
}

/** 引いた実装か呼び出し元の一覧（title は「X の実装」「X の呼び出し元」）。 */
export const navigationList = (pane: Locator, title: string) => pane.getByRole("list", { name: title, exact: true });

/** 一覧の中の、位置（path:line）のボタン。押すとその位置を開く。 */
export const navigationItem = (list: Locator, where: string | RegExp) =>
  list.getByRole("button", { name: where, exact: typeof where === "string" ? true : undefined }).first();

/** 定義や実装を開いたあと、前の位置に戻る。 */
export async function goBack(pane: Locator): Promise<void> {
  await pane.getByRole("button", { name: "← 前の位置に戻る" }).click();
}

/** n 行目の周辺情報（その行で判定している feature gate と、その行を変更した PR）。 */
export const lineDetails = (within: Page | Locator, n: number) =>
  within.getByRole("region", { name: `${n} 行目について`, exact: true });

/** permalink（<リポジトリの URL>/blob/<コミット>/<パス>#L<行>）を読んだもの。 */
export interface Permalink {
  repository: string;
  commit: string;
  path: string;
  line: number;
}

/** GitHub 形式の permalink を読む（sourcebrowser/git の Permalink と同じ形）。形が違えば undefined。 */
export function parsePermalink(url: string): Permalink | undefined {
  const m = /^(https:\/\/github\.com\/[^/]+\/[^/]+)\/blob\/([0-9a-f]{40})\/(.+)#L(\d+)$/.exec(url);
  if (!m) {
    return undefined;
  }
  const [, repository = "", commit = "", path = "", line = "0"] = m;
  return { repository, commit, path: decodeURIComponent(path), line: Number(line) };
}

/** permalink が指すファイルの、そのコミットでの中身の URL（raw.githubusercontent.com）。 */
export function rawFileUrl(p: Permalink): string {
  const repo = p.repository.replace(/^https:\/\/github\.com\//, "").replace(/\.git$/, "");
  return `https://raw.githubusercontent.com/${repo}/${p.commit}/${p.path}`;
}
