// 画面の操作で共通に使う部品。
import { expect, type Locator, type Page } from "@playwright/test";
import { namePrefix } from "./env";

/** ページで出た誤り（console.error と捕まえられなかった例外）を集める。最後に expect(errors).toEqual([]) で確かめる。 */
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

/**
 * notice（失敗の知らせ）が、元のエラー（英語）を閉じたまま出し、「元のエラーを見る」を押すと original を読めることを確かめる（#1036）。
 * 見えている文には、英語の文（空白で区切った英単語が4つ以上続く所）がないことも確かめる。
 */
export async function expectOriginalOnOpen(notice: Locator, original: string | RegExp): Promise<void> {
  const text = notice.locator("details pre");
  await expect(text).toBeHidden();
  expect(await notice.innerText(), "見えている文に英語の文がない").not.toMatch(/[a-z]+(?: [a-z]+){3,}/i);
  // 説明の文にも「元のエラーを見る」と書いてあることがあるので、文字ではなく、開く所の要素（summary）で探す。
  await notice.locator("summary").click();
  await expect(text).toBeVisible();
  await expect(text).toContainText(original);
}

/** 全体図で、name のコンポーネントの状態の表示。 */
export const componentState = (page: Page, name: string) => page.getByLabel(`${name} の状態`);

/** 全体図を開き、図が出るまで待つ。 */
export async function openOverview(page: Page): Promise<void> {
  await page.goto("/");
  await expect(page.getByLabel("コンポーネントの図")).toBeVisible();
}

/** 送信したオブジェクトの名前が重ならないよう、時刻から作った接尾辞。 */
export function uniqueSuffix(): string {
  return Date.now().toString(36);
}

/**
 * シナリオで作るものの名前（ゴール、Deployment、観測する箇所など）。前からあるものと見分けられるよう、どれも check9- で始める。
 * 前の回で残ったものだけを消したいときは、KAIDOKU_NAME_PREFIX で頭を変える。
 */
export function testName(what: string): string {
  return `${namePrefix}${what}-${uniqueSuffix()}`;
}
