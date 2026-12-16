// 全体図からコンポーネントのページに入り、各ページを順に開けることを確かめる（手順3の画面の通り道）。
import { expect, test } from "@playwright/test";
import { collectErrors, openAt } from "./support";

test("全体図からコンポーネントのページに入り、タブを順に開ける", async ({ page }) => {
  const errors = collectErrors(page);
  await openAt(page, "/");
  for (const name of ["etcd", "kube-apiserver", "kube-controller-manager", "kube-scheduler"]) {
    await expect(page.getByRole("link", { name: new RegExp(`^${name}`) })).toBeVisible();
  }

  await page.getByRole("link", { name: /^kube-controller-manager/ }).click();
  const nav = page.getByRole("navigation", { name: "コンポーネントのページ" });
  await expect(nav).toBeVisible();
  await expect(page.getByRole("row", { name: /^--v Level/ })).toBeVisible();

  await nav.getByRole("link", { name: "feature gate" }).click();
  await expect(page.getByRole("heading", { name: "feature gate" })).toBeVisible();
  // 最初はデフォルトから変えたものだけを出すので、デフォルト値のままの LegacyThing を出すには切り替える。
  await page.getByRole("switch", { name: "デフォルトから変えたものだけ" }).setChecked(false);
  await expect(page.getByRole("checkbox", { name: "LegacyThing を有効にする" })).toBeDisabled();

  await nav.getByRole("link", { name: "参照先" }).click();
  await expect(page.getByText(/まだビルドしていないので、参照先はありません/)).toBeVisible();

  await nav.getByRole("link", { name: "観測する箇所" }).click();
  await expect(page.getByRole("listitem", { name: "kcm-deployment-sync" })).toBeVisible();

  await nav.getByRole("link", { name: "ログ" }).click();
  await expect(page.getByRole("link", { name: "ビルドのログ" })).toBeVisible();

  await expect(page.getByRole("navigation", { name: "ゴール" })).toContainText("kube-controller-manager を調べる");
  expect(errors).toEqual([]);
});

test("上の案内からほかのページに移れる", async ({ page }) => {
  const errors = collectErrors(page);
  await openAt(page, "/");
  const pages: [string, RegExp][] = [
    ["データの送信", /データを送る/],
    ["トレース", /読むトレースを選ぶ/],
    ["スナップショット", /スナップショットを選ぶ/],
    ["ブレークポイント", /ブレークポイントを置く/],
    ["詳しく記録する関数", /詳しく記録する関数を選ぶ/],
  ];
  for (const [link, goal] of pages) {
    await page.getByRole("link", { name: link, exact: true }).first().click();
    await expect(page.getByRole("navigation", { name: "ゴール" })).toContainText(goal);
  }
  expect(errors).toEqual([]);
});

test("設定値を変えるとビルドし直しを始められる", async ({ page }) => {
  await openAt(page, "/components/kube-apiserver");
  await page.getByRole("switch", { name: "デフォルトから変えたものだけ" }).setChecked(false);
  await page.getByRole("textbox", { name: "--address の値" }).fill("127.0.0.1");
  await expect(page.getByLabel("変えた値")).toContainText("1 件の値を変えています。");
  await page.getByRole("button", { name: "ビルドし直す" }).click();
  await expect(page.getByRole("status")).toContainText("ビルドし直しを始めました");
});

test("設定値の名前を押すと、説明の全文と値をモーダルで読める", async ({ page }) => {
  const errors = collectErrors(page);
  await openAt(page, "/components/kube-apiserver");
  await page.getByRole("textbox", { name: "絞り込み" }).fill("verbosity");
  await expect(page.getByLabel("表示している件数")).toHaveText("2 件中 1 件");
  await page.getByRole("button", { name: "--v", exact: true }).click();
  const dialog = page.getByRole("dialog", { name: "--v" });
  await expect(dialog).toContainText("number for the log level verbosity");
  await dialog.getByRole("textbox", { name: "値を変える" }).fill("4");
  await expect(page.getByLabel("変えた値")).toContainText("1 件の値を変えています。");
  await page.keyboard.press("Escape");
  await expect(dialog).toBeHidden();
  await expect(page.getByRole("textbox", { name: "--v の値" })).toHaveValue("4");
  expect(errors).toEqual([]);
});

test("Cmd+K（Ctrl+K）で操作の一覧を開き、名前で絞ってページを移れる", async ({ page }) => {
  const errors = collectErrors(page);
  await openAt(page, "/traces");
  await page.keyboard.press("ControlOrMeta+K");
  const dialog = page.getByRole("dialog", { name: "操作の一覧" });
  await expect(dialog).toBeVisible();
  const search = dialog.getByRole("combobox", { name: "操作を探す" });
  await expect(search).toBeFocused();
  await search.fill("スナップ");
  await expect(dialog.getByRole("option")).toHaveText(["スナップショットを開く"]);
  await search.press("Enter");
  await expect(dialog).toBeHidden();
  await expect(page).toHaveURL(/\/snapshots$/);

  // ヘッダーのボタンからも開け、Escape で閉じる。
  await page.getByRole("banner").getByRole("button", { name: "操作の一覧を開く" }).click();
  await expect(dialog).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(dialog).toBeHidden();
  expect(errors).toEqual([]);
});
