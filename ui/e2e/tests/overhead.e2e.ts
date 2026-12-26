// 追跡のオーバーヘッドを測り、結果のトレースでまとめを見るのを、実際のブラウザで確かめる（#396）。
// フェイクのバックエンドは e2e/app/fakeServices.ts（測り始めてから2回目の読み取りで測り終える）。
import { expect, test, type Page } from "@playwright/test";
import { collectErrors, openAt } from "./support";

/** 記録のしかたで mode を選び、送る手順へ進む。記録のしかたを選ぶ手順にいるところから始める。 */
async function chooseMode(page: Page, mode: "送って記録する" | "追跡のオーバーヘッドを測る") {
  await page.getByRole("radio", { name: mode }).check();
  await page.getByRole("button", { name: "次へ" }).click();
}

/**
 * データの送信のページで Pod を選び、エディタにテンプレートが入るまで待つ。記録のしかたで「追跡のオーバーヘッドを測る」を
 * 選び、送る手順へ進む。
 */
async function choosePod(page: Page) {
  await openAt(page, "/submit");
  await page.getByLabel("種類").selectOption({ label: "v1 Pod" });
  await expect(page.getByRole("group", { name: "マニフェスト" }).locator(".view-lines")).toContainText("kind");
  await page.getByRole("button", { name: "次へ" }).click();
  await chooseMode(page, "追跡のオーバーヘッドを測る");
}

/** 文字を正規表現に入れるため、特別な意味を持つ文字をエスケープする。 */
const escapeRegExp = (text: string) => text.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");

/** トレースのオーバーヘッドのまとめの、label の行の値。名前が部分一致で重ならないよう、完全一致で探す。 */
const summaryValue = (page: Page, label: string) =>
  page
    .getByRole("region", { name: "追跡のオーバーヘッド" })
    .getByRole("term")
    .filter({ hasText: new RegExp(`^${escapeRegExp(label)}$`) })
    .locator("xpath=following-sibling::dd[1]");

test("送る回数を入れて測り、終わったら結果のトレースで2つの範囲を分けて見られる", async ({ page }) => {
  const errors = collectErrors(page);
  await choosePod(page);
  const form = page.getByRole("form", { name: "追跡のオーバーヘッドを測る" });
  const runs = form.getByLabel(/それぞれ送る回数/);
  await expect(runs).toHaveValue("15");

  await runs.fill("0");
  await expect(form.getByRole("button", { name: "測る" })).toBeDisabled();
  await expect(form.getByRole("alert")).toHaveText("送る回数は 1〜100 の整数で入れてください。");

  await runs.fill("8");
  await form.getByRole("button", { name: "測る" }).click();
  await expect(form.getByLabel("オーバーヘッドの測定の状態")).toContainText("8 回ずつ送って測っています");
  // 測っている途中は、1回ずつ送る記録のしかたに替えても送信を待つ。
  await page.getByRole("button", { name: "戻る" }).click();
  await chooseMode(page, "送って記録する");
  await expect(page.getByRole("button", { name: "送信" })).toBeDisabled();
  await page.getByRole("button", { name: "戻る" }).click();
  await chooseMode(page, "追跡のオーバーヘッドを測る");

  await form.getByRole("link", { name: "結果のトレース t-overhead" }).click();
  await expect(page.getByRole("heading", { name: "トレース t-overhead" })).toBeVisible();
  await expect(summaryValue(page, "送った回数")).toHaveText("それぞれ 8 回");
  await expect(summaryValue(page, "時間の差の中央値")).toHaveText("+300 ミリ秒");
  await expect(summaryValue(page, "差の中央値の95%信頼区間")).toHaveText("+200 ミリ秒 〜 +450 ミリ秒");
  await expect(summaryValue(page, "差の四分位範囲（25%〜75%）")).toHaveText("+250 ミリ秒 〜 +400 ミリ秒");
  expect(errors).toEqual([]);
});

test("送った回数が6回より少ないと、差の中央値の95%信頼区間は出せないと書く", async ({ page }) => {
  const errors = collectErrors(page);
  await choosePod(page);
  const form = page.getByRole("form", { name: "追跡のオーバーヘッドを測る" });
  await form.getByLabel(/それぞれ送る回数/).fill("3");
  await form.getByRole("button", { name: "測る" }).click();
  await form.getByRole("link", { name: "結果のトレース t-overhead" }).click();
  await expect(summaryValue(page, "差の中央値の95%信頼区間")).toHaveText("送った回数が6回より少ないので出せません");
  expect(errors).toEqual([]);
});
