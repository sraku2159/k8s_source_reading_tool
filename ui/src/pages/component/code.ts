/** リポジトリの直下の表示名。 */
export const repositoryRoot = "リポジトリの直下";

/** ディレクトリ dir（リポジトリからの相対パス、空なら直下）と名前をつなぐ。 */
export function joinPath(dir: string, name: string): string {
  return dir === "" ? name : `${dir}/${name}`;
}

/** path の親のディレクトリ。直下のものは空。 */
export function parentDir(path: string): string {
  const i = path.lastIndexOf("/");
  return i < 0 ? "" : path.slice(0, i);
}

/** 打ち込まれたパスを、リポジトリからの相対パスの形にそろえる（前後の空白と、先頭と末尾の / を除く）。 */
export function normalizePath(input: string): string {
  return input.trim().replace(/^\/+|\/+$/g, "");
}

/** dir までのたどり方。先頭はリポジトリの直下（path は空）。 */
export function dirCrumbs(dir: string): { name: string; path: string }[] {
  const parts = dir === "" ? [] : dir.split("/");
  return [
    { name: repositoryRoot, path: "" },
    ...parts.map((name, i) => ({ name, path: parts.slice(0, i + 1).join("/") })),
  ];
}

/** ソースコードのページの検索部分。file があれば、その line 行目を開く。 */
export function codeSearch(dir: string, file?: string, line?: number): string {
  const params = new URLSearchParams();
  if (dir !== "") {
    params.set("dir", dir);
  }
  if (file) {
    params.set("file", file);
    if (line !== undefined && line > 1) {
      params.set("line", String(line));
    }
  }
  const s = params.toString();
  return s === "" ? "" : `?${s}`;
}

/** 検索部分の line。数でないか 1 より小さければ 1。 */
export function parseLine(value: string | null): number {
  const n = Number(value);
  return Number.isInteger(n) && n >= 1 ? n : 1;
}
