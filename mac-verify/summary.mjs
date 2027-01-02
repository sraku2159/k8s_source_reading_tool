// Playwright の results.json から、通過、失敗、スキップの数と、落ちたシナリオの名前と最初のエラーを出す。
import { readFileSync } from "node:fs";

const report = JSON.parse(readFileSync(process.argv[2], "utf8"));
const { expected = 0, unexpected = 0, flaky = 0, skipped = 0 } = report.stats ?? {};
console.log(`通過 ${expected}、失敗 ${unexpected}、途中で通った ${flaky}、スキップ ${skipped}`);
const walk = (suite) => {
  for (const spec of suite.specs ?? []) {
    if (spec.ok) continue;
    const error = spec.tests?.flatMap((t) => t.results ?? []).find((r) => r.error)?.error?.message ?? "";
    console.log(`- 失敗: ${suite.file} ${spec.title}`);
    // 色を付ける制御文字を外し、最初の6行だけを出す。
    console.log(error.replace(/\u001b\[[0-9;]*m/g, "").split("\n").slice(0, 6).map((l) => `    ${l}`).join("\n"));
  }
  (suite.suites ?? []).forEach(walk);
};
(report.suites ?? []).forEach(walk);
