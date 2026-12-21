import { createRequire } from "node:module";
const require = createRequire("/Users/sotanakano/learn/k8s_source_reading_tool/.claude/worktrees/bridge-cse_0166BgcfgCcFrquz2qLfZdSa/ui/package.json");
const { chromium } = require("playwright");
const [out] = process.argv.slice(2);
const browser = await chromium.launch();
for (const scheme of ["dark", "light"]) {
  const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 }, deviceScaleFactor: 2, colorScheme: scheme });
  await ctx.addInitScript((s) => { try { localStorage.setItem("mantine-color-scheme-value", s); } catch {} }, scheme);
  const page = await ctx.newPage();
  await page.goto("http://127.0.0.1:8080/submit");
  await page.getByLabel("種類").selectOption({ label: "apps/v1 Deployment" });
  await page.waitForTimeout(2500);
  await page.screenshot({ path: `${out}/${scheme}/10-submit-side-panel-deployment.png` });
  const tabs = await page.getByRole("tab").allInnerTexts();
  console.log(scheme, "tabs:", tabs.join(","));
  for (const [name, file] of [["フィールド", "10-submit-side-panel-fields"], ["定義", "10-submit-side-panel-definition"]]) {
    const t = page.getByRole("tab", { name, exact: true });
    if (await t.count()) { await t.first().click(); await page.waitForTimeout(2000); await page.screenshot({ path: `${out}/${scheme}/${file}.png` }); console.log(scheme, file); }
  }
  await ctx.close();
}
await browser.close();
