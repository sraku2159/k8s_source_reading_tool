// 失敗したときの知らせを、本物の kaidoku-dev で確かめる（#1036）。理由は日本語で出て、バックエンドの元のエラー（英語）は、
// 「元のエラーを見る」を押したときだけ読める。ないものを開くだけで、クラスタとデータは変えない。
import { expect, test } from "@playwright/test";
import { expectOriginalOnOpen } from "./support/page";

const kcm = "kube-controller-manager";
/** 保存したものにない ID。 */
const missing = "check9-no-such-id";

const pages: { name: string; url: string; text: RegExp; original: RegExp }[] = [
  {
    name: "トレース",
    url: `/traces/${missing}`,
    text: /トレースの取得に失敗しました。トレースが見つかりません。/,
    original: /^\[not_found\] /,
  },
  {
    name: "読む画面のトレース",
    url: `/traces/${missing}/read/s1`,
    text: /トレースの取得に失敗しました。トレースが見つかりません。/,
    original: /^\[not_found\] /,
  },
  {
    name: "比べるトレース",
    url: `/traces/compare?a=${missing}-a&b=${missing}-b`,
    text: /トレース A: トレースの取得に失敗しました。トレースが見つかりません。/,
    original: /^\[not_found\] /,
  },
  {
    name: "ゴール",
    url: `/goals/${missing}`,
    text: /ゴールが見つかりません。すでに消えているかもしれません。/,
    original: /^\[not_found\] /,
  },
  {
    name: "スナップショットのダンプ",
    url: `/snapshots/${missing}/${kcm}`,
    text: /goroutine の一覧の取得に失敗しました。/,
    original: /^\[\w+\] /,
  },
  {
    name: "コンポーネントのログ",
    url: `/components/${missing}/logs`,
    text: /は定義にないコンポーネントです。/,
    original: /^\[not_found\] /,
  },
];

for (const { name, url, text, original } of pages) {
  test(`ない${name}を開くと、日本語の理由を出し、元のエラーは押すと読める`, async ({ page }) => {
    await page.goto(url);
    const alert = page.getByRole("alert").filter({ hasText: text }).first();
    await expect(alert).toBeVisible();
    await expectOriginalOnOpen(alert, original);
  });
}

test("ないソースのファイルを開くと、日本語の理由を出す", async ({ page }) => {
  await page.goto(`/components/${kcm}/code`);
  await page.getByRole("textbox", { name: "パスで開く" }).fill("pkg/check9-no-such-file.go");
  await page.getByRole("button", { name: "開く", exact: true }).click();
  const alert = page.getByRole("alert").filter({ hasText: "ソースコードの読み込みに失敗しました。" }).first();
  await expect(alert).toContainText("見つかりません");
  await expectOriginalOnOpen(alert, /^\[not_found\] /);
});

test("バックエンドにつながらないと、つながらないことを日本語で出し、つながると消える", async ({ page, context }) => {
  await page.goto("/disk");
  const recount = page.getByRole("button", { name: "数え直す" });
  await expect(recount).toBeEnabled({ timeout: 5 * 60_000 });
  await context.setOffline(true);
  await recount.click();
  const alert = page.getByRole("alert").filter({ hasText: "ディスクの使用量の取得に失敗しました。" });
  await expect(alert).toContainText("バックエンドにつながりません");
  await expectOriginalOnOpen(alert, /fetch/i);
  await context.setOffline(false);
  await recount.click();
  await expect(alert).toHaveCount(0, { timeout: 5 * 60_000 });
});
