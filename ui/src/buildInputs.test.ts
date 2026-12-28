// @vitest-environment node
import { readFileSync } from "node:fs";
import path from "node:path";
import ts from "typescript";
import { describe, expect, it } from "vitest";

const ui = path.resolve(import.meta.dirname, "..");
const root = path.dirname(ui);

/** Dockerfile の ui のステージが写すもの（リポジトリからの相対パス）。ほかのステージから写すものは含めない。 */
function copiedIntoImage(dockerfile: string): string[] {
  const stage = /^FROM \S+ AS ui$([\s\S]*?)^FROM /m.exec(dockerfile)?.[1] ?? "";
  return [...stage.matchAll(/^COPY (?!--from)(.+)$/gm)].flatMap((m) => (m[1] ?? "").trim().split(/\s+/).slice(0, -1));
}

/** npm run build の型の検査が読むファイル（node_modules と TypeScript 自身のものを除く。リポジトリからの相対パス）。 */
function buildInputs(): string[] {
  const config = path.join(ui, "tsconfig.build.json");
  const parsed = ts.getParsedCommandLineOfConfigFile(
    config,
    {},
    { ...ts.sys, onUnRecoverableConfigFileDiagnostic: () => undefined },
  );
  if (parsed === undefined || parsed.errors.length > 0) {
    throw new Error("tsconfig.build.json を読めません");
  }
  return ts
    .createProgram(parsed.fileNames, parsed.options)
    .getSourceFiles()
    .map((f) => path.relative(root, f.fileName))
    .filter((f) => !f.includes("node_modules/"));
}

describe("the image build", () => {
  // イメージの中には、Dockerfile が写したものしかない。写していないものを読むと、手元と CI では通るのに、kaidoku-dev up だけが失敗する。
  it("checks only the files that the Dockerfile copies", { timeout: 60_000 }, () => {
    const copied = copiedIntoImage(readFileSync(path.join(root, "Dockerfile"), "utf8"));
    expect(copied).toContain("ui/");
    const inputs = buildInputs();
    expect(inputs).toContain("ui/src/main.tsx");
    expect(inputs.filter((f) => !copied.some((c) => f === c || (c.endsWith("/") && f.startsWith(c))))).toEqual([]);
  });

  it("runs the type check without the tests", () => {
    const { scripts } = JSON.parse(readFileSync(path.join(ui, "package.json"), "utf8")) as {
      scripts: { build: string };
    };
    expect(scripts.build).toBe("tsc -p tsconfig.build.json && vite build");
  });
});
