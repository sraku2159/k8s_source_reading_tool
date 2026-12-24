// 画面の操作で共通に使う部品。
import { expect, type Page } from "@playwright/test";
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
