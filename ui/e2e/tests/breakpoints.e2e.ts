// ブレークポイントを置く・外すを、実際のブラウザで確かめる。
import { expect, test } from "@playwright/test";
import { collectErrors, openAt } from "./support";

test("ファイルと行で置き、関数の名前でも置き、外せる", async ({ page }) => {
  const errors = collectErrors(page);
  await openAt(page, "/breakpoints");
  await expect(page.getByText("ブレークポイントはまだありません")).toBeVisible();
  const form = page.getByRole("form", { name: "ブレークポイントを置く" });
  await form.getByRole("combobox", { name: "コンポーネント" }).selectOption("kube-scheduler");
  await form.getByRole("textbox").fill("pkg/scheduler/schedule_one.go:66");
  await form.getByRole("button", { name: "置く" }).click();
  const b1 = page.getByRole("listitem", { name: "ブレークポイント b1" });
  await expect(b1).toContainText("pkg/scheduler/schedule_one.go");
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
  const form = page.getByRole("form", { name: "ブレークポイントを置く" });
  await expect(form.getByRole("option", { name: "etcd" })).toBeAttached();
  await form.getByRole("textbox").fill("main.go:0");
  await form.getByRole("button", { name: "置く" }).click();
  await expect(page.getByRole("alert", { name: "位置の指定の誤り" })).toHaveText("行は1以上にしてください");
});
