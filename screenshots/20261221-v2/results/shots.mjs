// 明暗のスクショ。使い方: node shots.mjs <出力先> <goalId> [lossTraceId]
import { createRequire } from "node:module";
import { mkdirSync, writeFileSync } from "node:fs";
const require = createRequire("/Users/sotanakano/learn/k8s_source_reading_tool/.claude/worktrees/bridge-cse_0166BgcfgCcFrquz2qLfZdSa/ui/package.json");
const { chromium } = require("playwright");

const [out, goalId, lossTraceId] = process.argv.slice(2);
const base = "http://127.0.0.1:8080";
const log = [];
const note = (s) => { console.log(s); log.push(s); };

const browser = await chromium.launch();
for (const scheme of ["dark", "light"]) {
  const dir = `${out}/${scheme}`;
  mkdirSync(dir, { recursive: true });
  const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 }, deviceScaleFactor: 2, colorScheme: scheme });
  await ctx.addInitScript((s) => { try { localStorage.setItem("mantine-color-scheme-value", s); } catch {} }, scheme);
  const page = await ctx.newPage();
  const shot = async (name, opts = {}) => { await page.waitForTimeout(600); await page.screenshot({ path: `${dir}/${name}.png`, ...opts }); note(`${scheme}/${name}.png`); };
  const step = async (name, fn) => { try { await fn(); } catch (e) { note(`${scheme}/${name}: 失敗 ${String(e).split("\n")[0]}`); await page.screenshot({ path: `${dir}/${name}-failed.png` }).catch(() => {}); } };

  // 1. ゴールのページ: トレースから下書きする → 下書きの一覧
  await step("01-goal-draft", async () => {
    await page.goto(`${base}/goals/${goalId}`);
    const fs = page.getByRole("group", { name: "トレースから下書きする" });
    await fs.waitFor();
    await fs.scrollIntoViewIfNeeded();
    await shot("01-goal-draft-tools");
    await page.getByRole("button", { name: "下書きを作る" }).click();
    const list = page.getByRole("list", { name: "サブゴールの下書き" });
    await list.waitFor({ timeout: 60_000 });
    const n = await list.getByRole("listitem").count();
    note(`${scheme}: 下書き ${n} 件`);
    await list.scrollIntoViewIfNeeded();
    await shot("02-goal-draft-list");
    await shot("02-goal-draft-list-full", { fullPage: true });
    // 2. 範囲のモーダル
    await page.getByRole("button", { name: /下書き 1 の範囲を調整する/ }).click();
    const dlg = page.getByRole("dialog");
    await dlg.waitFor();
    await shot("03-goal-range-modal");
    await page.keyboard.press("Escape");
    await dlg.waitFor({ state: "hidden" });
    // サブゴールの「読む」（サブゴールは API で範囲を3つに分けて入れてある。下書きでは置き換えない）
    await page.reload();
    const subs = page.getByRole("list", { name: "サブゴール", exact: true });
    await subs.waitFor();
    await subs.scrollIntoViewIfNeeded();
    await shot("04-goal-subgoal-read");
  });

  // 3. 読む画面のヘッダー。J・K で今のサブゴールが変わるところ
  await step("05-read-header", async () => {
    await page.goto(`${base}/goals/${goalId}`);
    const links = page.getByRole("link", { name: /の範囲を読む画面で開く$/ });
    await links.first().waitFor();
    const count = await links.count();
    const target = count > 1 ? links.nth(1) : links.first();
    await target.click();
    const nav = page.getByRole("navigation", { name: "ゴール" });
    await nav.waitFor();
    await page.waitForTimeout(2500);
    const first = (await nav.innerText()).replace(/\s+/g, " ");
    note(`${scheme}: 読む画面を開いたときのゴールの並び: ${first}`);
    await shot("05-read-header-start", { clip: { x: 0, y: 0, width: 1440, height: 260 } });
    await shot("05-read-start-full");
    // K で前のステップへ。サブゴールが変わるまで押す（最大 40 回）。
    let changed = "";
    for (let i = 1; i <= 40; i++) {
      await page.keyboard.press("k");
      await page.waitForTimeout(400);
      const now = (await nav.innerText()).replace(/\s+/g, " ");
      if (now !== first) { changed = now; note(`${scheme}: K を ${i} 回でゴールの並びが変わった: ${now}`); break; }
    }
    if (!changed) note(`${scheme}: K を 40 回押してもゴールの並びは変わらなかった`);
    await shot("06-read-header-after-k", { clip: { x: 0, y: 0, width: 1440, height: 260 } });
    await shot("06-read-after-k-full");
    // J で戻す
    for (let i = 1; i <= 40; i++) {
      await page.keyboard.press("j");
      await page.waitForTimeout(400);
      const now = (await nav.innerText()).replace(/\s+/g, " ");
      if (now === first) { note(`${scheme}: J を ${i} 回で元のサブゴールに戻った`); break; }
    }
    await shot("07-read-header-after-j", { clip: { x: 0, y: 0, width: 1440, height: 260 } });
  });

  // 4. /traces の「トレースを入れるゴール」
  await step("08-traces-goal-select", async () => {
    await page.goto(`${base}/traces`);
    const sel = page.getByLabel("トレースを入れるゴール");
    await sel.waitFor();
    await shot("08-traces-goal-select");
    const sec = page.getByRole("region", { name: "画面の外から送るときの記録" });
    await sec.screenshot({ path: `${dir}/08-traces-goal-select-section.png` });
    note(`${scheme}/08-traces-goal-select-section.png`);
  });

  // 5. トレース画面の「取りこぼし」の行
  if (lossTraceId) {
    await step("09-trace-loss", async () => {
      await page.goto(`${base}/traces/${lossTraceId}`);
      const show = page.getByRole("button", { name: "関係しない処理も出す" });
      if (await show.isVisible({ timeout: 5000 }).catch(() => false)) await show.click();
      const badge = page.getByText("取りこぼし", { exact: true }).first();
      await badge.waitFor({ timeout: 60_000 });
      await badge.scrollIntoViewIfNeeded();
      await page.mouse.wheel(0, -200);
      await shot("09-trace-loss-row");
    });
  }

  // 6. /submit の横のパネル
  await step("10-submit-side-panel", async () => {
    await page.goto(`${base}/submit`);
    await page.waitForTimeout(3000);
    await shot("10-submit-side-panel");
  });

  // 7. 設定のモーダルの説明のタブ
  await step("11-settings-modal", async () => {
    await page.goto(`${base}/components/kube-controller-manager`);
    await page.waitForTimeout(3000);
    await page.getByRole("button", { name: "すべて表示する" }).click();
    await page.getByPlaceholder(/名前か説明の一部で絞り込む/).fill("concurrent-deployment-syncs");
    await page.waitForTimeout(800);
    await page.locator("main button[aria-haspopup=dialog]").first().click();
    const dlg = page.getByRole("dialog");
    await dlg.waitFor();
    await shot("11-settings-modal-overview");
    await dlg.getByRole("tab", { name: "定義" }).click();
    await page.waitForTimeout(1500);
    await shot("12-settings-modal-definition");
  });
  await ctx.close();
}
await browser.close();
writeFileSync(`${out}/shots-log.txt`, log.join("\n") + "\n");
