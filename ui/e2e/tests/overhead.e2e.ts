// 追跡の重さを測り、結果のトレースでまとめを見るのを、実際のブラウザで確かめる（#396）。
// 偽のバックエンドは e2e/app/fakeServices.ts（測り始めてから2回目の読み取りで測り終える）。
import { expect, test, type Page } from "@playwright/test";
import { collectErrors, openAt } from "./support";

/** データの送信のページで Pod を選び、エディタにテンプレートが入るまで待つ。 */
async function choosePod(page: Page) {
  await openAt(page, "/submit");
  await page.getByLabel("種類").selectOption({ label: "v1 Pod" });
  await expect(page.getByRole("group", { name: "マニフェスト" }).locator(".view-lines")).toContainText("kind");
}

/** トレースの重さのまとめの、label の行の値。 */
const summaryValue = (page: Page, label: string) =>
  page
    .getByRole("region", { name: "追跡の重さ" })
    .getByRole("term")
    .filter({ hasText: label })
    .locator("xpath=following-sibling::dd[1]");

test("組の数を入れて測り、終わったら結果のトレースで2つの範囲を分けて見られる", async ({ page }) => {
  const errors = collectErrors(page);
  await choosePod(page);
  const form = page.getByRole("form", { name: "追跡の重さを測る" });
  const runs = form.getByLabel(/組の数/);
  await expect(runs).toHaveValue("15");

  await runs.fill("0");
  await expect(form.getByRole("button", { name: "測る" })).toBeDisabled();
  await expect(form.getByRole("alert")).toHaveText("組の数は 1〜100 の整数で入れてください。");

  await runs.fill("8");
  await form.getByRole("button", { name: "測る" }).click();
  await expect(form.getByLabel("重さの測定の状態")).toContainText("8 組を測っています");
  await expect(page.getByRole("button", { name: "送信" })).toBeDisabled();

  await form.getByRole("link", { name: "結果のトレース t-overhead" }).click();
  await expect(page.getByRole("heading", { name: "トレース t-overhead" })).toBeVisible();
  await expect(summaryValue(page, "組の数")).toHaveText("8 組");
  await expect(summaryValue(page, "差の中央値")).toHaveText("+300 ミリ秒");
  await expect(summaryValue(page, "中央値の95%範囲")).toHaveText("+200 ミリ秒 〜 +450 ミリ秒");
  await expect(summaryValue(page, "差の25%〜75%")).toHaveText("+250 ミリ秒 〜 +400 ミリ秒");
  expect(errors).toEqual([]);
});

test("組が6より少ないと、中央値の95%範囲は決められないと書く", async ({ page }) => {
  const errors = collectErrors(page);
  await choosePod(page);
  const form = page.getByRole("form", { name: "追跡の重さを測る" });
  await form.getByLabel(/組の数/).fill("3");
  await form.getByRole("button", { name: "測る" }).click();
  await form.getByRole("link", { name: "結果のトレース t-overhead" }).click();
  await expect(summaryValue(page, "中央値の95%範囲")).toHaveText("組が6より少ないので決められません");
  expect(errors).toEqual([]);
});
