// ブレークポイントを置く・外すを、実際のブラウザで確かめる。
import { expect, test, type Locator, type Page } from "@playwright/test";
import { collectErrors, openAt } from "./support";

/** 「ブレークポイントを置く」を押してモーダルを開き、その中のフォームを返す。 */
async function openForm(page: Page): Promise<Locator> {
  await page.getByRole("button", { name: "ブレークポイントを置く", exact: true }).click();
  const form = page.getByRole("dialog").getByRole("form", { name: "ブレークポイントを置く" });
  await expect(form).toBeVisible();
  return form;
}

test("ファイルと行で置き、関数の名前でも置き、外せる", async ({ page }) => {
  const errors = collectErrors(page);
  await openAt(page, "/breakpoints");
  await expect(page.getByText("ブレークポイントはまだありません")).toBeVisible();
  const form = await openForm(page);
  await form.getByRole("combobox", { name: "コンポーネント" }).selectOption("kube-scheduler");
  await form.getByRole("textbox").fill("pkg/scheduler/schedule_one.go:66");
  await form.getByRole("button", { name: "置く" }).click();
  const b1 = page.getByRole("listitem", { name: "ブレークポイント b1" });
  await expect(b1).toContainText("pkg/scheduler/schedule_one.go");
  // 置けたらモーダルを閉じる。開き直すと位置は空になっている。
  await expect(form).toHaveCount(0);
  await openForm(page);
  await expect(form.getByRole("textbox")).toHaveValue("");

  await form.getByRole("textbox").fill("main.main");
  await form.getByRole("button", { name: "置く" }).click();
  await expect(page.getByRole("listitem", { name: "ブレークポイント b2" })).toContainText("main.main");

  await b1.getByRole("button", { name: "ブレークポイント b1 を外す" }).click();
  await expect(b1).toHaveCount(0);
  await page
    .getByRole("listitem", { name: "ブレークポイント b2" })
    .getByRole("button", { name: "ブレークポイント b2 を外す" })
    .click();
  await expect(page.getByText("ブレークポイントはまだありません")).toBeVisible();
  await expect(page.getByLabel("止まっているコンポーネント")).toHaveText("止まっているコンポーネントはありません");
  expect(errors).toEqual([]);
});

test("正しくない位置は送る前に知らせる", async ({ page }) => {
  await openAt(page, "/breakpoints");
  const form = await openForm(page);
  await expect(form.getByRole("option", { name: "etcd" })).toBeAttached();
  await form.getByRole("textbox").fill("main.go:0");
  await form.getByRole("button", { name: "置く" }).click();
  await expect(page.getByRole("alert", { name: "位置の指定のエラー" })).toHaveText("行は1以上にしてください");
});
