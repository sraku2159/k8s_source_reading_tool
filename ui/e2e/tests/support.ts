// ブラウザのテストで共通に使う手順。フェイクのバックエンドの値は e2e/app/fakeServices.ts にある。
import { expect, type Page } from "@playwright/test";

const appPath = "/e2e/app/index.html";

/** ページで起きたエラー（コンソールの error と、捕まえられなかった例外）を集める。 */
export function collectErrors(page: Page): string[] {
  const errors: string[] = [];
  page.on("console", (msg) => {
    if (msg.type() === "error") {
      errors.push(msg.text());
    }
  });
  page.on("pageerror", (err) => errors.push(err.message));
  return errors;
}

/** データの送信のページで、種類の一覧を開き、label（例: v1 Pod）の種類を選ぶ。 */
export async function chooseKind(page: Page, label: string) {
  await page.getByRole("button", { name: /^種類 / }).click();
  await page.getByRole("listbox", { name: "種類を探す" }).getByRole("option", { name: label, exact: true }).click();
}

/**
 * route（例: /breakpoints）から始めてテスト用のページを開く。フェイクのバックエンドは最初の状態に戻る。
 * 開く URL にはハッシュを付けないので、いつもページを読み込み直す（ハッシュだけが変わる移動にならない）。
 */
export async function openAt(page: Page, route: string) {
  await page.goto(`${appPath}?route=${encodeURIComponent(route)}`);
  await expect(page.getByRole("link", { name: "kaidoku-dev" })).toBeVisible();
}
