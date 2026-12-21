import { createRequire } from "node:module";
const require = createRequire("/Users/sotanakano/learn/k8s_source_reading_tool/.claude/worktrees/bridge-cse_0166BgcfgCcFrquz2qLfZdSa/ui/package.json");
const { chromium } = require("playwright");
const [out, id] = process.argv.slice(2);
const browser = await chromium.launch();
for (const scheme of ["dark", "light"]) {
  const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 }, deviceScaleFactor: 2, colorScheme: scheme });
  await ctx.addInitScript((s) => { try { localStorage.setItem("mantine-color-scheme-value", s); } catch {} }, scheme);
  const page = await ctx.newPage();
  page.setDefaultTimeout(180_000);
  const t0 = Date.now();
  await page.goto(`http://127.0.0.1:8080/traces/${id}`);
  const badge = page.getByText("取りこぼし", { exact: true });
  await badge.first().waitFor();
  console.log(scheme, "relatedのみの表示で取りこぼしの行", await badge.count(), "件", (Date.now() - t0) / 1000, "s");
  await badge.first().scrollIntoViewIfNeeded();
  await page.mouse.wheel(0, -250);
  await page.waitForTimeout(800);
  await page.screenshot({ path: `${out}/${scheme}/09-trace-loss-row.png` });
  await page.goto(`http://127.0.0.1:8080/traces/${id}`);
  await page.waitForTimeout(1500);
  await page.screenshot({ path: `${out}/${scheme}/09-trace-loss-top.png` });
  await ctx.close();
}
await browser.close();
