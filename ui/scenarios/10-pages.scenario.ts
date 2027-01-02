// メニュー、操作の一覧、全体図のパネル、コンポーネントのページ、使える機能、ディスクのページを、本物の kaidoku-dev で確かめる。
// 設定値を画面で変えるシナリオでは、ビルドし直しは押さない（長いログのシナリオだけが、ログを詳しくしてビルドし直し、最後に戻す）。名前の [番号] は、画面と操作の一覧の番号。
import { expect, test, type APIRequestContext, type Locator, type Page } from "@playwright/test";
import { chooseTone, backgroundColor } from "../e2e/tests/readScreen";
import { call, cleanUpStep } from "./support/api";
import { ensureClusterRunning } from "./support/cluster";
import {
  currentSettings,
  flagRow,
  gateRow,
  getSettings,
  openSettings,
  rebuildTimeoutMs,
  restoreSettings,
  settingsRegion,
  squash,
} from "./support/component";
import { deleteDeployments, waitNoRecording } from "./support/detail";
import { components } from "./support/env";
import { GoalBox, submitForGoal } from "./support/goals";
import { cleanupKubeconfig } from "./support/kubectl";
import { collectErrors, openOverview, testName } from "./support/page";
import { rpc } from "./support/rpc";
import { openKind, openSendStep } from "./support/submit";

const kcm = "kube-controller-manager";
const apiserver = "kube-apiserver";

/** 公式ドキュメントを取ってきて探し終わるまで待つ時間（初めてのときは docs を取ってくる）。 */
const docsTimeoutMs = 5 * 60_000;

test.beforeEach(async ({ request }) => {
  await ensureClusterRunning(request);
});

test.afterAll(() => {
  cleanupKubeconfig();
});

const menu = (page: Page) => page.getByRole("navigation", { name: "ページ", exact: true });
const goalBar = (page: Page) => page.getByRole("navigation", { name: "ゴール" });

/** 操作の一覧を開き、query で絞って、名前が label の操作を選ぶ。 */
async function runCommand(page: Page, query: string, label: string): Promise<void> {
  await page.keyboard.press("ControlOrMeta+K");
  const dialog = page.getByRole("dialog", { name: "操作の一覧" });
  await dialog.getByRole("combobox", { name: "操作を探す" }).fill(query);
  await dialog.getByRole("option", { name: label }).click();
  await expect(dialog).toBeHidden();
}

test("[1][5] 左のメニューから10のページに移り、ヘッダーの名前で全体図に戻る", async ({ page }) => {
  const errors = collectErrors(page);
  await openOverview(page);
  const pages: [string, RegExp, string][] = [
    ["ゴールの一覧", /\/goals$/, "ゴールを選ぶ"],
    ["データの送信", /\/submit$/, "データを送る"],
    ["トレース", /\/traces$/, "読むトレースを選ぶ"],
    ["ブレークポイント", /\/breakpoints$/, "ブレークポイントを置く"],
    ["スナップショット", /\/snapshots$/, "スナップショットを選ぶ"],
    ["詳しく記録する関数", /\/detailed-functions$/, "詳しく記録する関数を選ぶ"],
    ["使える機能", /\/features$/, "使える機能を確かめる"],
    ["ディスク", /\/disk$/, "ディスクの使用量を見る"],
    ["ツールの設定", /\/settings$/, "ツールの設定を変える"],
    ["全体図", /\/$/, "クラスタの様子を見る"],
  ];
  for (const [link, url, goal] of pages) {
    const item = menu(page).getByRole("link", { name: link, exact: true });
    await item.click();
    await expect(page).toHaveURL(url);
    await expect(item).toHaveAttribute("aria-current", "page");
    await expect(goalBar(page).locator("[aria-current=page]")).toHaveText(goal);
  }
  await menu(page).getByRole("link", { name: "ディスク", exact: true }).click();
  await expect(page).toHaveURL(/\/disk$/);
  await page.getByRole("banner").getByRole("link", { name: "kaidoku-dev" }).click();
  await expect(page).toHaveURL(/\/$/);
  await expect(page.getByLabel("コンポーネントの図")).toBeVisible();
  expect(errors).toEqual([]);
});

test("ツールの設定で、消えるトレースを確かめてから残す日数を変え、開き直しても残り、デフォルトに戻す", async ({
  page,
}) => {
  const errors = collectErrors(page);
  await page.goto("/settings");
  const section = page.getByRole("region", { name: "トレースを残す日数" });
  await expect(section, "前に保存した日数があれば、先にデフォルトに戻しておく").toContainText(
    "いまの値: 7日（デフォルト）",
  );
  const days = section.getByLabel("変えたあとの日数");
  const check = section.getByRole("button", { name: "消えるトレースを確かめる" });
  const confirmation = section.getByRole("group", { name: "変更の確認" });

  await days.fill("0");
  await check.click();
  await expect(section).toContainText("1 から 3650 までの整数で入れてください");

  // 短い日数は、確かめるだけでやめる。何も変わらない。
  await days.fill("1");
  await check.click();
  await expect(confirmation).toContainText("1日に変え");
  await confirmation.getByRole("button", { name: "やめる" }).click();
  await expect(confirmation).toBeHidden();
  await expect(section).toContainText("いまの値: 7日（デフォルト）");

  // 長い日数なら、7日でも消えるものしか消えない。
  await days.fill("3650");
  await check.click();
  await confirmation.getByRole("button", { name: /^3650日に変え/ }).click();
  await expect(section.getByRole("status")).toContainText("トレースを残す日数を 3650日に変えました。");
  await page.reload();
  await expect(section).toContainText("いまの値: 3650日（この画面で保存した値）");

  await section.getByRole("button", { name: "デフォルト（7日）に戻す" }).click();
  await confirmation.getByRole("button", { name: /^7日に変え/ }).click();
  await expect(section).toContainText("いまの値: 7日（デフォルト）");
  expect(errors).toEqual([]);
});

test("ツールの設定で、GitHub のトークンを保存し、値が表示されないことを確かめて削除する", async ({ page }) => {
  const errors = collectErrors(page);
  await page.goto("/settings");
  const section = page.getByRole("region", { name: "GitHub のトークン" });
  await expect(
    section,
    "保存したトークンがあれば、先に削除しておく（同じものが要るなら、GitHub で作り直す）",
  ).toContainText("いまの状態: 未設定");
  await expect(section.getByRole("button", { name: "いまのトークンを試す" })).toBeDisabled();
  await expect(section.getByRole("button", { name: "保存したトークンを削除" })).toBeDisabled();

  // 本物ではないトークンを使う。GitHub が断るので、受け付けられなかったことが出る。
  const token = "kaidoku-scenario-not-a-real-token";
  await section.getByLabel("トークン", { exact: true }).fill(token);
  await section.getByRole("button", { name: "保存して試す" }).click();
  await expect(section).toContainText("GitHub がこのトークンを受け付けませんでした。");
  await expect(section).toContainText("いまの状態: 設定済み（この画面で");
  await page.reload();
  await expect(section).toContainText("いまの状態: 設定済み（この画面で");
  await expect(section.getByLabel("入れ替えるトークン")).toHaveValue("");
  expect(await page.content()).not.toContain(token);

  await section.getByRole("button", { name: "保存したトークンを削除" }).click();
  await expect(section).toContainText("いまの状態: 未設定");
  expect(errors).toEqual([]);
});

test("ツールの設定で、測るときに送る回数を変えると、開き直しても残り、「データの送信」に入り、デフォルトに戻せる", async ({
  page,
}) => {
  const errors = collectErrors(page);
  await page.goto("/settings");
  const setting = page
    .getByRole("region", { name: "追跡のオーバーヘッドの測定" })
    .getByRole("group", { name: /それぞれ送る回数/ });
  await expect(setting, "保存した値があれば、先にデフォルトに戻しておく").toContainText(
    "いまの値: 15 回（デフォルト）",
  );
  await expect(setting.getByRole("button", { name: "デフォルト（15 回）に戻す" })).toBeDisabled();
  const input = setting.getByLabel("変えたあとの値（回）");
  await input.fill("101");
  await setting.getByRole("button", { name: "保存" }).click();
  await expect(setting).toContainText("1 から 100 までの整数で入れてください");
  await input.fill("7");
  await setting.getByRole("button", { name: "保存" }).click();
  await expect(setting).toContainText("7 回に変えました。");
  await page.reload();
  await expect(setting).toContainText("いまの値: 7 回（この画面で保存した値）");

  await openKind(page, "v1 ConfigMap");
  await openSendStep(page, "追跡のオーバーヘッドを測る");
  await expect(page.getByLabel(/それぞれ送る回数/)).toHaveValue("7");

  await page.goto("/settings");
  await setting.getByRole("button", { name: "デフォルト（15 回）に戻す" }).click();
  await expect(setting).toContainText("いまの値: 15 回（デフォルト）");
  expect(errors).toEqual([]);
});

test("[6][7] 操作の一覧をキーとボタンで開き、絞り込んでページを移り、色とメニューを変える", async ({ page }) => {
  const errors = collectErrors(page);
  await page.goto("/traces");
  const dialog = page.getByRole("dialog", { name: "操作の一覧" });
  const search = dialog.getByRole("combobox", { name: "操作を探す" });

  // キーで開き、打った語で絞って、Enter で移る。
  await expect(menu(page)).toBeVisible();
  await page.keyboard.press("ControlOrMeta+K");
  await expect(search).toBeFocused();
  await search.fill("ディスク");
  await expect(dialog.getByRole("option")).toHaveText(["ディスクを開く"]);
  await search.press("Enter");
  await expect(page).toHaveURL(/\/disk$/);
  await expect(dialog).toBeHidden();

  // ブレークポイントとスナップショットのページも、ゴールを開かずに移れる。
  for (const [label, url] of [
    ["ブレークポイント", /\/breakpoints$/],
    ["スナップショット", /\/snapshots$/],
  ] as const) {
    await runCommand(page, label, `${label}を開く`);
    await expect(page).toHaveURL(url);
  }

  // ボタンで開き、当てはまらない語を打つ。Escape で閉じる。
  await page.getByRole("banner").getByRole("button", { name: "操作の一覧を開く" }).click();
  await search.fill("ない操作の名前");
  await expect(dialog).toContainText("当てはまる操作はありません。");
  await page.keyboard.press("Escape");
  await expect(dialog).toBeHidden();

  // 画面の色とメニューも、一覧から変えられる。
  const html = page.locator("html");
  await runCommand(page, "明るい", "画面を明るい色にする");
  await expect(html).toHaveAttribute("data-mantine-color-scheme", "light");
  await runCommand(page, "暗い", "画面を暗い色にする");
  await expect(html).toHaveAttribute("data-mantine-color-scheme", "dark");
  await runCommand(page, "メニュー", "メニューを畳む");
  await expect(menu(page)).toHaveAttribute("data-rail", "true");
  await runCommand(page, "メニュー", "メニューを広げる");
  await expect(menu(page)).not.toHaveAttribute("data-rail");
  expect(errors).toEqual([]);
});

test("[9] 画面の色を「OS に合わせる」にすると、OS の設定が変わったときに画面の色も変わる", async ({ page }) => {
  const errors = collectErrors(page);
  await page.goto("/disk");
  const html = page.locator("html");
  await page.getByRole("banner").getByText("OS に合わせる", { exact: true }).click();
  await page.emulateMedia({ colorScheme: "light" });
  await expect(html).toHaveAttribute("data-mantine-color-scheme", "light");
  await page.emulateMedia({ colorScheme: "dark" });
  await expect(html).toHaveAttribute("data-mantine-color-scheme", "dark");
  // 開き直しても「OS に合わせる」のまま。
  await page.reload();
  await expect(page.getByRole("radio", { name: "OS に合わせる" })).toBeChecked();
  await page.emulateMedia({ colorScheme: "light" });
  await expect(html).toHaveAttribute("data-mantine-color-scheme", "light");
  expect(errors).toEqual([]);
});

test("[10] 4つの色調は、どれも背景の色が違い、開き直しても残る", async ({ page }) => {
  const errors = collectErrors(page);
  await page.goto("/disk");
  await page.getByRole("banner").getByText("暗い", { exact: true }).click();
  const body = page.locator("body");
  const seen = new Set<string>();
  for (const tone of ["青みの灰色", "灰色", "暖かい灰色", "緑がかった灰色"]) {
    await chooseTone(page, tone);
    await expect.poll(async () => seen.has(await backgroundColor(body)), { message: `${tone} の背景の色` }).toBe(false);
    seen.add(await backgroundColor(body));
  }
  await page.reload();
  await expect(page.getByRole("banner").getByRole("combobox", { name: "色調" })).toHaveValue("greenGray");
  expect(errors).toEqual([]);
});

test("[11] 狭い画面で、ナビを開いてページを移り、画面の色を変える", async ({ page }) => {
  const errors = collectErrors(page);
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto("/traces");
  await page.getByRole("button", { name: "ナビを開く" }).click();
  await menu(page).getByText("明るい", { exact: true }).click();
  await expect(page.locator("html")).toHaveAttribute("data-mantine-color-scheme", "light");
  await menu(page).getByRole("link", { name: "ディスク", exact: true }).click();
  await expect(page).toHaveURL(/\/disk$/);
  await expect(page.getByRole("heading", { name: "ディスク", exact: true })).toBeInViewport();
  expect(errors).toEqual([]);
});

test("[15][16] 全体図のパネルから前後のコンポーネントに移り、7つのページを開く", async ({ page }) => {
  const errors = collectErrors(page);
  await page.goto(`/?component=${apiserver}`);
  const panel = (name: string) => page.getByRole("dialog", { name });
  await panel(apiserver).getByRole("region", { name: "つながる先" }).getByRole("link", { name: "etcd" }).click();
  await expect(panel("etcd")).toBeVisible();
  await expect(page).toHaveURL(/component=etcd/);
  await panel("etcd").getByRole("region", { name: "つながる元" }).getByRole("link", { name: apiserver }).click();
  await expect(panel(apiserver)).toBeVisible();
  await expect(page).toHaveURL(new RegExp(`component=${apiserver}`));

  const pages = panel(apiserver).getByRole("navigation", { name: `${apiserver} のページ` });
  const links = await pages.getByRole("link").evaluateAll((all) => all.map((a) => a.getAttribute("href") ?? ""));
  expect(links).toHaveLength(7);
  for (const href of links) {
    await page.goto(`/?component=${apiserver}`);
    await pages.locator(`a[href="${href}"]`).click();
    await expect(page).toHaveURL(new RegExp(`${href}$`));
    await expect(panel(apiserver)).toBeHidden();
  }
  expect(errors).toEqual([]);
});

test("[55] コンポーネントのページのタブで7つのページを移り、どのコンポーネントでも開ける", async ({ page }) => {
  const errors = collectErrors(page);
  for (const component of components) {
    await page.goto(`/components/${component}`);
    const tabs = page.getByRole("navigation", { name: "コンポーネントのページ" }).getByRole("link");
    await expect(tabs).toHaveCount(7);
    for (let i = 0; i < 7; i++) {
      await tabs.nth(i).click();
      await expect(tabs.nth(i)).toHaveAttribute("aria-current", "page");
      await expect(goalBar(page)).toContainText(`${component} を調べる`);
    }
    // 開くたびに前のページの読み込みを止めるので、読めなかったという通知が出ていないことを、最後のログのページで見る。
    await expect(page.getByLabel("ログの行")).toBeVisible();
    await expect(page.getByRole("alert")).toHaveCount(0);
  }
  expect(errors).toEqual([]);
});

/** 絞り込みの右の「N 件中 M 件」を読む。 */
async function shownCount(region: Locator): Promise<{ total: number; shown: number }> {
  const text = (await region.getByLabel("表示している件数").textContent()) ?? "";
  const m = /^(\d+) 件中 (\d+) 件$/.exec(squash(text));
  expect(m, `件数の表示: ${text}`).not.toBeNull();
  return { total: Number(m?.[1]), shown: Number(m?.[2]) };
}

test("[59] 設定値を「デフォルトから変えたものだけ」と文字で絞り込む", async ({ page, request }) => {
  const errors = collectErrors(page);
  const { flags } = await getSettings(request, kcm);
  await page.goto(`/components/${kcm}`);
  const region = settingsRegion(page, "設定値");
  const changed = flags.filter((f) => f.value !== undefined).length;
  // 開いた直後は、デフォルトから変えたものだけを出す。
  await expect(region.getByRole("switch", { name: "デフォルトから変えたものだけ" })).toBeChecked();
  await expect(region.getByLabel("表示している件数")).toHaveText(`${flags.length} 件中 ${changed} 件`);
  await region.getByRole("switch", { name: "デフォルトから変えたものだけ" }).setChecked(false);
  await expect(region.getByLabel("表示している件数")).toHaveText(`${flags.length} 件中 ${flags.length} 件`);

  const input = region.getByRole("textbox", { name: "絞り込み" });
  await input.fill("concurrent-deployment-syncs");
  await expect(flagRow(page, "concurrent-deployment-syncs")).toBeVisible();
  expect((await shownCount(region)).shown).toBeLessThan(flags.length);
  await input.fill("kaidoku-no-such-flag");
  await expect(region).toContainText("「kaidoku-no-such-flag」を含むものはありません。");
  expect(errors).toEqual([]);
});

test("[66] 設定値のモーダルの「使い方」で、公式ドキュメントのページを開く", async ({ page }) => {
  const errors = collectErrors(page);
  const flag = "enable-admission-plugins";
  await openSettings(page, apiserver);
  await page.getByRole("button", { name: `--${flag}`, exact: true }).click();
  const dialog = page.getByRole("dialog", { name: `--${flag}` });
  await dialog.getByRole("tab", { name: "使い方" }).click();
  const docs = dialog.getByRole("button", { name: / を開く$/ });
  await expect(docs.first()).toBeVisible({ timeout: docsTimeoutMs });
  const title = ((await docs.first().getAttribute("aria-label")) ?? "").replace(/ を開く$/, "");
  await docs.first().click();
  // 本文の題名と、GitHub のファイルへのリンク。本文の名前には、見つけた所の強調表示が付く。
  await expect(dialog.getByText(title, { exact: true }).first()).toBeVisible();
  await expect(dialog.getByRole("link", { name: "GitHub でこのファイルを開く" })).toHaveAttribute(
    "href",
    /^https:\/\/github\.com\/kubernetes\/website\/blob\//,
  );
  await expect(dialog.locator("[data-name-match]").first()).toBeInViewport();
  await dialog.getByRole("button", { name: "一覧に戻る" }).click();
  await expect(docs.first()).toBeVisible();
  expect(errors).toEqual([]);
});

test("[67] 設定値のモーダルの中で値を変えると、表の値と変えた件数も変わり、空にすると戻る", async ({ page }) => {
  const errors = collectErrors(page);
  const flag = "concurrent-deployment-syncs";
  const region = await openSettings(page, kcm);
  const row = page.getByLabel(`--${flag} の値`, { exact: true });
  const before = await row.inputValue();
  await region.getByRole("textbox", { name: "絞り込み" }).fill(flag);
  await page.getByRole("button", { name: `--${flag}`, exact: true }).click();
  const dialog = page.getByRole("dialog", { name: `--${flag}` });
  const value = dialog.getByRole("textbox", { name: "値を変える" });
  await value.fill("7");
  await page.keyboard.press("Escape");
  await expect(dialog).toBeHidden();
  await expect(row).toHaveValue("7");
  await expect(region.getByLabel("変えた値")).toContainText("1 件の値を変えています。");
  await row.fill(before);
  await expect(region.getByLabel("変えた値")).toContainText("最後のビルドの指定から変えた値はありません。");
  expect(errors).toEqual([]);
});

/** feature gate と、その KEP（GetComponentSettings の JSON のうち使う所）。 */
interface GateJson {
  name: string;
  lockToDefault?: boolean;
  default?: boolean;
  kep?: { number?: string; title?: string; url?: string };
}

const gatesOf = async (request: APIRequestContext) =>
  (
    await call<{ featureGates?: GateJson[] }>(
      request,
      rpc("ClusterService", "GetComponentSettings", {
        component: apiserver,
      }),
    )
  ).featureGates ?? [];

test("[71][73] feature gate を名前と KEP の番号で絞り込み、固定された gate は変えられない", async ({
  page,
  request,
}) => {
  const errors = collectErrors(page);
  const gates = await gatesOf(request);
  const region = await openSettings(page, apiserver, "feature-gates");
  const input = region.getByRole("textbox", { name: "絞り込み" });

  // KEP の題名は Kubernetes のソースにないので、番号で絞り込む。
  const numbered = gates.find((g) => g.kep?.number !== undefined);
  expect(numbered, "KEP の番号のある feature gate がない").toBeDefined();
  const kep = `KEP-${numbered?.kep?.number ?? ""}`;
  await input.fill(kep);
  await expect(gateRow(page, numbered?.name ?? "")).toContainText(kep);
  expect((await shownCount(region)).shown).toBe(gates.filter((g) => `KEP-${g.kep?.number ?? ""}`.includes(kep)).length);

  const locked = gates.find((g) => g.lockToDefault);
  expect(locked, "デフォルト値に固定された feature gate がない").toBeDefined();
  await input.fill(locked?.name ?? "");
  const row = gateRow(page, locked?.name ?? "");
  await expect(row).toContainText("（デフォルト値に固定）");
  await expect(row.getByRole("checkbox")).toBeDisabled();
  await expect(row.getByRole("checkbox")).toBeChecked({ checked: locked?.default ?? false });
  await page.getByRole("button", { name: locked?.name ?? "", exact: true }).click();
  const dialog = page.getByRole("dialog", { name: locked?.name ?? "" });
  await expect(dialog).toContainText("デフォルト値に固定されているので、変えられません。");
  await expect(dialog.getByRole("checkbox", { name: "有効にする" })).toBeDisabled();
  expect(errors).toEqual([]);
});

test("[74] feature gate のモーダルで、概要、定義、関連、使い方と、KEP のリンクを見る", async ({ page, request }) => {
  const errors = collectErrors(page);
  const gate = (await gatesOf(request)).find((g) => g.kep?.url && !g.lockToDefault);
  expect(gate, "KEP のリンクのある feature gate がない").toBeDefined();
  const name = gate?.name ?? "";
  const region = await openSettings(page, apiserver, "feature-gates");
  await region.getByRole("textbox", { name: "絞り込み" }).fill(name);
  await page.getByRole("button", { name, exact: true }).click();
  const dialog = page.getByRole("dialog", { name, exact: true });
  await expect(
    dialog.getByRole("link", { name: gate?.kep?.title || `KEP-${gate?.kep?.number ?? ""}` }),
  ).toHaveAttribute("href", gate?.kep?.url ?? "");
  // 定義: 参照先のソースの行へのリンク。
  await dialog.getByRole("tab", { name: "定義" }).click();
  await expect(dialog.getByRole("link", { name: /\.go:\d+$/ }).first()).toBeVisible();
  // 関連: 使っている箇所を数えて並べるか、見つからなかったと出す。
  await dialog.getByRole("tab", { name: "関連" }).click();
  await expect(dialog.getByText(/合わせて \d+ 件あります|使っている箇所が見つかりませんでした/).first()).toBeVisible({
    timeout: docsTimeoutMs,
  });
  // 使い方: 公式ドキュメントのページを並べるか、見つからなかったと出す。
  await dialog.getByRole("tab", { name: "使い方" }).click();
  await expect(dialog.getByText(/\d+ ページあります|出てくるページは見つかりませんでした/).first()).toBeVisible({
    timeout: docsTimeoutMs,
  });
  await expect(dialog.getByRole("alert")).toHaveCount(0);
  // 定義のリンクを押すと、その行をソースコードのページで開く。
  await dialog.getByRole("tab", { name: "定義" }).click();
  await dialog
    .getByRole("link", { name: /\.go:\d+$/ })
    .first()
    .click();
  await expect(page).toHaveURL(new RegExp(`/components/${apiserver}/code\\?`));
  expect(errors).toEqual([]);
});

/** 開いたログの行の数が、しばらく変わらなくなるまで待って返す（ログは少しずつ届く）。 */
async function settledLogCount(page: Page): Promise<number> {
  const read = async () =>
    Number(/^(\d+) 行中/.exec((await page.getByLabel("表示している行数").textContent()) ?? "")?.[1]);
  let last = -1;
  await expect
    .poll(
      async () => {
        const now = await read();
        const same = now === last;
        last = now;
        return same;
      },
      { intervals: [1_000], timeout: 60_000 },
    )
    .toBe(true);
  return last;
}

test("[81] ログを文字で絞り込む", async ({ page }) => {
  const errors = collectErrors(page);
  await page.goto(`/components/${apiserver}/logs?kind=build`);
  const lines = page.getByLabel("ログの行").getByRole("listitem");
  await expect(lines.first()).toBeVisible();
  await settledLogCount(page);
  const texts = await lines.locator("span").allTextContents();
  // 全部の行には出てこない語を、ログの中から選ぶ。
  const word = texts
    .flatMap((t) => t.match(/[A-Za-z]{5,}/g) ?? [])
    .find((w) => texts.some((t) => !t.toLowerCase().includes(w.toLowerCase())));
  expect(word, "絞り込みに使える語がビルドのログにない").toBeDefined();
  const matching = texts.filter((t) => t.toLowerCase().includes((word ?? "").toLowerCase()));
  // 大文字と小文字は区別しない。
  const input = page.getByRole("textbox", { name: "ログの絞り込み" });
  await input.fill((word ?? "").toUpperCase());
  await expect(page.getByLabel("表示している行数")).toHaveText(`${texts.length} 行中 ${matching.length} 行`);
  await expect(lines).toHaveCount(matching.length);
  await input.fill("kaidoku-no-such-line");
  await expect(page.getByText("「kaidoku-no-such-line」を含む行はありません。")).toBeVisible();
  await input.fill("");
  await expect(lines).toHaveCount(texts.length);
  expect(errors).toEqual([]);
});

test("[83] 長いログでは、新しい5000行だけを出し、省いた行の数を書く", async ({ page, request }) => {
  test.setTimeout(3 * rebuildTimeoutMs);
  const errors = collectErrors(page);
  const settings = currentSettings(await getSettings(request, kcm));
  // 起動してからすぐのクラスタではログが短いので、kube-controller-manager のログを詳しくして（--v=10）、5000行を超えさせる。
  try {
    await restoreSettings(request, kcm, { ...settings, flags: { ...settings.flags, v: "10" } });
    await page.goto(`/components/${kcm}/logs`);
    const omitted = page.getByLabel("省いた行");
    await expect(omitted).toBeVisible({ timeout: 10 * 60_000 });
    await expect(omitted).toHaveText(/^古い [1-9]\d* 行は省いています。新しい 5000 行だけを表示しています。$/);
    await expect(page.getByLabel("ログの行").getByRole("listitem")).toHaveCount(5000);
  } finally {
    await restoreSettings(request, kcm, settings);
  }
  expect(errors).toEqual([]);
});

test("[228][229][230][231] 使える機能の一覧でコンポーネントを選び、調べ直し、機能を使うページを開く", async ({
  page,
}) => {
  const errors = collectErrors(page);
  await page.goto("/features");
  const matrix = page.getByRole("table", { name: "機能の一覧" });
  for (const component of components) {
    await matrix.getByRole("button", { name: component, exact: true }).click();
    await expect(page).toHaveURL(new RegExp(`component=${component}$`));
    const details = page.getByRole("region", { name: `${component} の詳細` });
    await expect(details.getByRole("heading", { name: component })).toBeVisible();
    // 起動しているコンポーネントは、ビルドも起動も使える。
    for (const feature of ["ビルド", "起動"]) {
      const row = details.getByRole("row").filter({ has: page.getByText(feature, { exact: true }) });
      await expect(row.first()).toContainText("使える");
    }
  }
  // 使えないものには、足りないものが書いてある。
  for (const row of await page
    .getByRole("table", { name: / の機能$/ })
    .getByRole("row")
    .all()) {
    if ((await row.getByText("使えない", { exact: true }).count()) > 0) {
      await expect(row.getByRole("listitem").first()).toBeVisible();
    }
  }
  const asked = page.waitForResponse((r) => r.url().includes("FeatureService") && r.request().method() === "POST");
  await page.getByRole("button", { name: "調べ直す" }).click();
  expect((await asked).ok()).toBe(true);
  await expect(page.getByRole("button", { name: "調べ直す" })).toBeEnabled({ timeout: 2 * 60_000 });
  await expect(matrix.getByRole("button", { name: "etcd", exact: true })).toBeVisible();

  const target = "etcd";
  await page.goto(`/features?component=${target}`);
  const links = page
    .getByRole("region", { name: `${target} の詳細` })
    .getByRole("link", { name: "この機能を使うページを開く" });
  await expect(links.first()).toBeVisible();
  const hrefs = await links.evaluateAll((all) => all.map((a) => a.getAttribute("href") ?? ""));
  for (const href of hrefs) {
    await page.goto(`/features?component=${target}`);
    await page.locator(`a[href="${href}"]`).filter({ hasText: "この機能を使うページを開く" }).first().click();
    await expect.poll(() => page.url().replace(/^https?:\/\/[^/]+/, "")).toBe(href);
    await expect(goalBar(page)).toBeVisible();
  }
  expect(errors).toEqual([]);
});

test("[232][233] 外の定義の一覧を見て、渡したディレクトリがあれば読み直す", async ({ page }) => {
  const errors = collectErrors(page);
  await page.goto("/features");
  const section = page.getByRole("region", { name: "外の定義" });
  const kinds = section.getByRole("table", { name: "定義の種類" }).getByRole("row");
  await expect(kinds.nth(1)).toBeVisible();
  const before = await kinds.count();
  const reload = section.getByRole("button", { name: "定義を読み直す" });
  if (await reload.isEnabled()) {
    await reload.click();
    await expect(reload).toBeEnabled();
    await expect(section.getByRole("status")).toContainText("に定義を読み直しました。使っているファイル");
    await expect(kinds).toHaveCount(before);
  } else {
    // 渡していないので、押せない理由を書き、どの種類もデフォルトの定義を使っている。
    await expect(section).toContainText("渡したディレクトリがないので、読み直すものがありません。");
    await expect(section.getByText("デフォルト", { exact: true })).toHaveCount(before - 1);
  }
  expect(errors).toEqual([]);
});

test.describe("ディスクのページ", () => {
  const box = new GoalBox();
  const created: string[] = [];

  test.beforeEach(async ({ request }) => {
    await box.start(request);
  });

  test.afterEach(async ({ request }) => {
    await cleanUpStep(() => waitNoRecording(request));
    deleteDeployments(created.splice(0));
    await box.finish(request);
  });

  test("[237][238][240] 使用量を数え直し、トレースを結んだゴールのリンクからゴールを開く", async ({
    page,
    request,
  }) => {
    const errors = collectErrors(page);
    const title = testName("disk-goal");
    const goal = await box.create(request, { title });
    const name = testName("disk");
    created.push(name);
    await submitForGoal(request, goal, name);

    await page.goto("/disk");
    const space = page.getByRole("region", { name: "ディスクの空き" });
    await expect(space).toBeVisible({ timeout: 2 * 60_000 });
    const measured = await space.locator("time").textContent();
    // 動いているコンポーネントのバージョンは消せない。
    const versions = page.getByRole("table", { name: "バージョンごとの使用量" });
    const running = versions.getByRole("row").filter({ hasText: apiserver });
    await expect(running.getByRole("checkbox").first()).toBeDisabled();

    // 数え直すと、数えた時刻が進む（画面の時刻は秒まで）。
    await page.waitForTimeout(1_100);
    await page.getByRole("button", { name: "数え直す" }).click();
    await expect(space.locator("time")).not.toHaveText(measured ?? "", { timeout: 2 * 60_000 });

    await versions.getByRole("link", { name: title, exact: true }).first().click();
    await expect(page).toHaveURL(new RegExp(`/goals/${goal}`));
    expect(errors).toEqual([]);
  });
});
