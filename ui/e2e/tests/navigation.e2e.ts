// 全体図からコンポーネントのページに入り、各ページを順に開けることを確かめる（手順3の画面の通り道）。
// 全体図のノードを押すと、ページを移らずに右のパネルに要約が出て、パネルのリンクから各ページへ進む（#712）。
import { expect, test } from "@playwright/test";
import { collectErrors, openAt } from "./support";

test("全体図からコンポーネントのページに入り、タブを順に開ける", async ({ page }) => {
  const errors = collectErrors(page);
  await openAt(page, "/");
  for (const name of ["etcd", "kube-apiserver", "kube-controller-manager", "kube-scheduler"]) {
    await expect(page.getByRole("link", { name: new RegExp(`^${name}`) })).toBeVisible();
  }

  // ノードを押すと、ページを移らずに右のパネルに要約が出る。開いているコンポーネントは URL のクエリに持つ。
  await page.getByRole("link", { name: /^kube-controller-manager/ }).click();
  const panel = page.getByRole("dialog", { name: "kube-controller-manager" });
  await expect(panel).toBeVisible();
  await expect(page).toHaveURL(/component=kube-controller-manager/);
  await expect(page.getByRole("navigation", { name: "ゴール" })).toContainText("クラスタの様子を見る");

  // パネルの「設定値」から、コンポーネントのページに移る。
  await panel
    .getByRole("navigation", { name: "kube-controller-manager のページ" })
    .getByRole("link", { name: "設定値" })
    .click();
  await expect(panel).toBeHidden();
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

// ブレークポイントとスナップショットは、ゴールのページと読む画面の横のパネルから使うので、メニューにはない（#699）。
test("左のメニューからほかのページに移れる", async ({ page }) => {
  const errors = collectErrors(page);
  await openAt(page, "/");
  const menu = page.getByRole("navigation", { name: "ページ" });
  const pages: [string, RegExp][] = [
    ["ゴールの一覧", /ゴールを選ぶ/],
    ["データの送信", /データを送る/],
    ["トレース", /読むトレースを選ぶ/],
    ["詳しく記録する関数", /詳しく記録する関数を選ぶ/],
    ["全体図", /クラスタの様子を見る/],
  ];
  for (const [link, goal] of pages) {
    await menu.getByRole("link", { name: link, exact: true }).click();
    await expect(page.getByRole("navigation", { name: "ゴール" })).toContainText(goal);
    await expect(menu.getByRole("link", { name: link, exact: true })).toHaveAttribute("aria-current", "page");
  }
  for (const removed of ["ブレークポイント", "スナップショット"]) {
    await expect(menu.getByRole("link", { name: removed, exact: true })).toHaveCount(0);
  }
  expect(errors).toEqual([]);
});

test("狭い画面では、ヘッダーがゴールの一覧に重ならず、色調と画面の色はメニューの中で変えられる", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await openAt(page, "/traces");
  const header = page.getByRole("banner");
  await expect(page.getByRole("navigation", { name: "ゴール" })).toContainText("読むトレースを選ぶ");
  // 中身が折り返すと、ヘッダーの高さからはみ出して下に重なる。
  const bottoms = await header.evaluate((h) => ({
    header: h.getBoundingClientRect().bottom,
    content: Math.max(...[...h.querySelectorAll("*")].map((e) => e.getBoundingClientRect().bottom)),
  }));
  expect(bottoms.content).toBeLessThanOrEqual(bottoms.header);
  await header.getByRole("button", { name: "ナビを開く" }).click();
  await expect(page.getByRole("combobox", { name: "色調" })).toBeVisible();
  await expect(page.getByRole("radiogroup", { name: "画面の色" })).toBeVisible();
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
  await search.fill("詳しく");
  await expect(dialog.getByRole("option")).toHaveText(["詳しく記録する関数を開く"]);
  await search.press("Enter");
  await expect(dialog).toBeHidden();
  await expect(page).toHaveURL(/\/detailed-functions$/);

  // メニューから外したページ（#699）は、操作の一覧にもない。
  await page.keyboard.press("ControlOrMeta+K");
  await expect(dialog).toBeVisible();
  await search.fill("スナップ");
  await expect(dialog.getByRole("option")).toHaveCount(0);
  await page.keyboard.press("Escape");
  await expect(dialog).toBeHidden();

  // ヘッダーのボタンからも開け、Escape で閉じる。
  await page.getByRole("banner").getByRole("button", { name: "操作の一覧を開く" }).click();
  await expect(dialog).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(dialog).toBeHidden();
  expect(errors).toEqual([]);
});
