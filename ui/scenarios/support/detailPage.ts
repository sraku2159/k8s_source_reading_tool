// 詳しい記録、スナップショット、ブレークポイント、観測する箇所のページを操作する部品。05-detail と 14-detail-more で使う。
import { expect, type Locator, type Page } from "@playwright/test";
import { traceUrl } from "./detail";

/** トレースを開き、記録が完了した表示になるまで待つ。 */
export async function openFinishedTrace(page: Page, traceId: string): Promise<void> {
  await page.goto(traceUrl(traceId));
  await expect(page.getByLabel("記録の状態")).toHaveText(/^完了/, { timeout: 5 * 60_000 });
}

/**
 * scope（フォームかダイアログ）の、コンポーネントを選ぶ入力。名前は部分一致でなく全体で比べる。選んだコンポーネントが動いていないと、
 * 「動いていないコンポーネントの案内」も同じフォームに出るので、部分一致では2つに当たる。
 */
export const componentSelect = (scope: Locator) => scope.getByRole("combobox", { name: "コンポーネント", exact: true });

/**
 * scope（フォームかダイアログ）の、ブレークポイントの位置の入力。名前は全体で比べる。読めない位置を書くと「位置の指定のエラー」も
 * 出るので、部分一致では2つに当たる。
 */
export const locationInput = (scope: Locator) => scope.getByRole("textbox", { name: "位置", exact: true });

/** ブレークポイントのページで、component の location（関数の名前）にブレークポイントを置く。 */
export async function setBreakpoint(page: Page, component: string, location: string): Promise<void> {
  await page.goto("/breakpoints");
  // 置くフォームはモーダルの中にある（#526）。
  await page.getByRole("button", { name: "ブレークポイントを置く", exact: true }).click();
  const form = page.getByRole("dialog").getByRole("form", { name: "ブレークポイントを置く" });
  const select = componentSelect(form);
  await expect(select.locator("option", { hasText: component })).toHaveCount(1);
  await select.selectOption(component);
  await locationInput(form).fill(location);
  await form.getByRole("button", { name: "置く" }).click();
  await expect(page.getByRole("alert", { name: "操作の失敗" })).toHaveCount(0);
  await expect(page.getByRole("list", { name: "置いたブレークポイント" })).toContainText(location);
}

/** スナップショットの一覧の、id の行。 */
export const snapshotItem = (page: Page, id: string) =>
  page
    .getByRole("list", { name: "スナップショット", exact: true })
    .getByRole("listitem", { name: `スナップショット ${id}` });

/** 観測する箇所のページの、足す定義のフォームに書いて「足す」を押す。 */
export async function addProbe(
  page: Page,
  id: string,
  fn: string,
  extract: readonly [string, string][],
): Promise<void> {
  const form = page.getByRole("form", { name: "観測する箇所を足す" });
  await form.getByLabel("ID", { exact: true }).fill(id);
  await form.getByLabel("関数", { exact: true }).fill(fn);
  await form.getByRole("radio", { name: "関数の入口" }).check();
  await form.getByLabel("ステップの種類", { exact: true }).fill("scenario-added");
  for (const [i, [name, expr]] of extract.entries()) {
    if (i > 0) {
      await form.getByRole("button", { name: "取り出す値を増やす" }).click();
    }
    await form.getByLabel(`取り出す値 ${i + 1} の名前`).fill(name);
    await form.getByLabel(`取り出す値 ${i + 1} の式`).fill(expr);
  }
  await form.getByRole("button", { name: "足す", exact: true }).click();
}
