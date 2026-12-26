import { readdirSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, it } from "vitest";

/** ファイル名から、import で書く名前（拡張子と .test を除いた名前）を返す。 */
function moduleName(file: string): string {
  return file.replace(/(\.test)?\.(d\.ts|tsx?|jsx?|css)$/, "");
}

/** dir の下のディレクトリごとに、大文字と小文字だけが違う名前の組を返す。 */
function caseCollisions(dir: string): string[][] {
  const entries = readdirSync(dir, { withFileTypes: true });
  const byLower = new Map<string, Set<string>>();
  for (const e of entries) {
    const name = e.isDirectory() ? e.name : moduleName(e.name);
    const key = name.toLowerCase();
    byLower.set(key, (byLower.get(key) ?? new Set()).add(name));
  }
  const here = [...byLower.values()]
    .filter((names) => names.size > 1)
    .map((names) => [...names].map((n) => join(dir, n)));
  const below = entries.filter((e) => e.isDirectory()).flatMap((e) => caseCollisions(join(dir, e.name)));
  return [...here, ...below];
}

describe("file names", () => {
  // macOS のデフォルトのファイルシステムは大文字と小文字を区別しないので、"./LineDetails" が lineDetails.ts を指してしまう。
  it("has no two modules in a directory whose names differ only in case", () => {
    expect(caseCollisions(join(import.meta.dirname))).toEqual([]);
  });
});
