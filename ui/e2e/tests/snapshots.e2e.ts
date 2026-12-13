// スナップショットを取る・一覧で見る・消すを、実際のブラウザで確かめる。
import { expect, test } from "@playwright/test";
import { collectErrors, openAt } from "./support";

test("スナップショットを取ると一覧に出て、確かめてから消せる", async ({ page }) => {
  const errors = collectErrors(page);
  await openAt(page, "/snapshots");
  await expect(page.getByText(/^スナップショットはまだありません/)).toBeVisible();

  await page.getByRole("button", { name: "スナップショットを取る" }).click();
  await expect(page.getByLabel("スナップショットの結果")).toContainText(
    "スナップショット s1 を取りました。止めた時間: 85 ミリ秒。",
  );
  const s1 = page.getByRole("listitem", { name: "スナップショット s1" });
  await expect(s1).toContainText("ディスクの使用量 500.0 MiB（ファイルの大きさ 3.0 GiB）");
  await expect(s1.getByRole("link", { name: "kube-apiserver のダンプの goroutine を見る" })).toBeVisible();

  await page.getByRole("button", { name: "スナップショットを取る" }).click();
  await expect(page.getByRole("listitem", { name: "スナップショット s2" })).toBeVisible();

  await s1.getByRole("button", { name: "消す" }).click();
  await expect(s1.getByLabel("削除の確認")).toContainText("トレースは残ります");
  await s1.getByRole("button", { name: "やめる" }).click();
  await expect(s1).toBeVisible();

  await s1.getByRole("button", { name: "消す" }).click();
  await s1.getByRole("button", { name: "消してよい" }).click();
  await expect(s1).toHaveCount(0);
  await expect(page.getByRole("listitem", { name: "スナップショット s2" })).toBeVisible();
  expect(errors).toEqual([]);
});
