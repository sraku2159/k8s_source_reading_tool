// ビルドし直しを伴う操作のうち、01-cluster と 08-edit にないものを、本物の kaidoku-dev で確かめる。名前の頭の [番号] は、
// 画面と操作の一覧の番号。kube-controller-manager だけをビルドし直し、終わったら、始める前の設定値で、書き換えのないビルドに戻す。
import { expect, test, type APIRequestContext, type Page } from "@playwright/test";
import { editorLines, readCenter } from "../e2e/tests/readScreen";
import { call, cleanUpStep, clusterStatus, settledRunning } from "./support/api";
import { ensureClusterRunning } from "./support/cluster";
import {
  callWhenIdle,
  currentSettings,
  flagLoadedCell,
  flagRow,
  getSettings,
  openSettings,
  pressRebuild,
  rebuildOnPage,
  rebuildTimeoutMs,
  sameSettings,
  type SettingsInput,
} from "./support/component";
import { deleteDeployments, firstStepOf, submitAndWait, waitNoRecording } from "./support/detail";
import { components } from "./support/env";
import { GoalBox, openGoalPage, submitForGoal } from "./support/goals";
import { cleanupKubeconfig } from "./support/kubectl";
import { collectErrors, openOverview, testName, uniqueSuffix } from "./support/page";
import { rpc } from "./support/rpc";

const kcm = "kube-controller-manager";
const goals = new GoalBox();
const created: string[] = [];

let before: SettingsInput;

function newName(what: string): string {
  const name = testName(what);
  created.push(name);
  return name;
}

async function buildEdit(request: APIRequestContext): Promise<string> {
  return (await clusterStatus(request)).components.find((s) => s.component === kcm)?.edit ?? "";
}

test.beforeEach(async ({ request }) => {
  await ensureClusterRunning(request);
  before = currentSettings(await getSettings(request, kcm));
  expect(await buildEdit(request), "始める前は、書き換えを重ねていない").toBe("");
  await goals.start(request);
});

test.afterEach(async ({ request }) => {
  await cleanUpStep(() => waitNoRecording(request));
  await goals.finish(request);
  // 始める前の設定値で、書き換えのないビルドに戻す。
  const failed = (await clusterStatus(request)).components.some((s) => s.component === kcm && s.buildError);
  const changed = !sameSettings(currentSettings(await getSettings(request, kcm)), before);
  if (failed || changed || (await buildEdit(request)) !== "") {
    await callWhenIdle(
      request,
      rpc("ClusterService", "RebuildComponent", { component: kcm, settings: before, edit: "" }),
    );
    await expect
      .poll(
        async () => {
          const status = await clusterStatus(request);
          const own = status.components.find((s) => s.component === kcm);
          return (
            settledRunning(status, components) &&
            !own?.buildError &&
            (own?.edit ?? "") === "" &&
            sameSettings(currentSettings(await getSettings(request, kcm)), before)
          );
        },
        { timeout: rebuildTimeoutMs, intervals: [5_000, 15_000] },
      )
      .toBe(true);
  }
});

test.afterAll(() => {
  deleteDeployments(created);
  cleanupKubeconfig();
});

/** 読む画面で syncDeployment の先頭に line を足し、メモ note を付けて、残してからビルドし直しを頼む。 */
async function editSyncDeployment(page: Page, request: APIRequestContext, line: string, note: string): Promise<void> {
  const trace = await submitAndWait(request, newName("edit"));
  const step = await firstStepOf(request, trace.id, "kcm-deployment-sync");
  await page.goto(`/traces/${encodeURIComponent(trace.id)}/read/${encodeURIComponent(step.id)}`);
  const center = readCenter(page);
  const signature = /syncDeployment\(ctx\scontext\.Context,\skey\sstring\)\serror\s\{/;
  await expect(editorLines(center)).toContainText(signature);
  await center.getByRole("switch", { name: "ソースを書き換える" }).check();
  await editorLines(center).locator(".view-line").filter({ hasText: signature }).first().click();
  await page.keyboard.press("End");
  await page.keyboard.press("Enter");
  await page.keyboard.insertText(line);
  const edit = center.getByRole("group", { name: "書き換え" });
  await edit.getByRole("textbox", { name: /メモ（なくてもよい）$/ }).fill(note);
  await edit.getByRole("button", { name: /を残してビルドし直す$/ }).click();
}

test("[187][56][17][78] ビルドが通らない書き換えをすると、エラーのファイルと行が画面に出て、前のビルドに戻せる", async ({
  page,
  request,
}) => {
  test.setTimeout(3 * rebuildTimeoutMs);
  const errors = collectErrors(page);
  const note = testName("broken");
  // バージョンの ID は中身から決まるので、同じ中身を残すと、前に流したときのバージョンとメモがそのまま使われる。
  const missingFunction = `check9NoSuchFunction${uniqueSuffix()}`;
  await editSyncDeployment(page, request, `${missingFunction}()`, note);
  // 書き換えた画面に、もとのファイルの名前と行で、コンパイルエラーが出る。
  const wrong = new RegExp(
    `pkg/controller/deployment/deployment_controller\\.go:\\d+:\\d+\\s*undefined: ${missingFunction}`,
  );
  await expect(readCenter(page).getByRole("alert", { name: "ビルドし直しの失敗" })).toContainText(
    "ビルドに失敗しました。起動はし直していません。",
    { timeout: rebuildTimeoutMs },
  );
  await expect(readCenter(page).getByRole("list", { name: "コンパイルエラー" })).toContainText(wrong);

  // コンポーネントのページと、全体図のパネルにも、ログを開かなくても出る。状態は「失敗」のまま、動いていることも書く。
  await page.goto(`/components/${kcm}`);
  const failure = page.getByRole("alert", { name: "ビルドの失敗" });
  await expect(failure).toContainText("前のビルドのプロセスが動き続けています");
  await expect(failure.getByRole("list", { name: "コンパイルエラー" })).toContainText(wrong);
  await expect(page.getByLabel("状態", { exact: true })).toHaveText("失敗（前のビルドで動作中）");
  await openOverview(page);
  await page.goto(`/?component=${kcm}`);
  const panel = page.getByRole("dialog", { name: kcm });
  const inPanel = panel.getByRole("alert", { name: "ビルドの失敗" });
  await expect(inPanel.getByRole("list", { name: "コンパイルエラー" })).toContainText(wrong);
  await panel.getByRole("link", { name: "ビルドのログを見る" }).click();
  await expect(page).toHaveURL(new RegExp(`/components/${kcm}/logs\\?kind=build$`));
  const log = page.getByRole("list", { name: "ログの行" });
  await expect(log).toContainText(`undefined: ${missingFunction}`);
  await expect(log).not.toContainText("/files/0.go:");

  // 前のビルドのプロセスが動き続けるので、送って記録できる。
  await submitAndWait(request, newName("after-broken"));

  // 残した書き換えは、トレースを取っていないほうに畳んで入り、開いて見られる。
  await page.goto(`/components/${kcm}/edits`);
  const untraced = page.getByRole("region", { name: /^トレースを取っていないバージョン$/ });
  await expect(untraced.getByText(note)).toHaveCount(0);
  await untraced.getByRole("button", { name: "開いて見る" }).click();
  await expect(untraced.getByText(note)).toBeVisible();
  await untraced.getByRole("button", { name: "閉じる" }).click();
  await expect(untraced.getByText(note)).toHaveCount(0);

  // 「前のビルドに戻す」で、書き換えのないビルドに戻り、失敗の表示が消える。
  await page.goto(`/components/${kcm}`);
  await failure.getByRole("button", { name: "前のビルドに戻す" }).click();
  await expect(failure).toHaveCount(0, { timeout: rebuildTimeoutMs });
  await expect(page.getByLabel("状態", { exact: true })).toHaveText("起動中", { timeout: rebuildTimeoutMs });
  expect(await buildEdit(request)).toBe("");
  expect(sameSettings(currentSettings(await getSettings(request, kcm)), before)).toBe(true);
  expect(errors).toEqual([]);
});

test("[79][204] 書き換えて取ったトレースを、書き換えの一覧とゴールのページから開く", async ({ page, request }) => {
  test.setTimeout(2 * rebuildTimeoutMs + 15 * 60_000);
  const errors = collectErrors(page);
  const note = testName("goal-edit");
  await editSyncDeployment(page, request, `klog.InfoS("${note}")`, note);
  await expect(readCenter(page).getByRole("status")).toHaveText("ビルドし直して、起動しました。", {
    timeout: rebuildTimeoutMs,
  });

  // 一覧に最初から出るのは5件なので、6件取る。
  const id = await goals.create(request, { title: testName("edits") });
  const taken: string[] = [];
  for (let i = 0; i < 6; i++) {
    taken.push((await submitForGoal(request, id, newName(`goal-edit-${i}`))).id);
  }
  for (const open of [
    () => page.goto(`/components/${kcm}/edits`).then(() => undefined),
    () => openGoalPage(page, id),
  ]) {
    await open();
    const card = page.getByRole("article").filter({ hasText: note });
    await expect(card).toHaveCount(1);
    const links = card.getByRole("list", { name: /で取ったトレース$/ }).getByRole("link");
    await expect(links).toHaveCount(5);
    await card.getByRole("button", { name: "残りの 1 件も出す" }).click();
    await expect(links).toHaveCount(6);
    const hrefs = await links.evaluateAll((els) => els.map((el) => el.getAttribute("href") ?? ""));
    expect(new Set(hrefs)).toEqual(new Set(taken.map((t) => `/traces/${encodeURIComponent(t)}`)));
  }
  await expect(page.getByRole("region", { name: new RegExp(`^${kcm} のバージョン$`) })).toBeVisible();
  expect(errors).toEqual([]);
});

test("[68][62] リースの期間を延ばす値を入れ、起動を最初から記録してビルドし直す", async ({ page, request }) => {
  test.setTimeout(3 * rebuildTimeoutMs);
  const errors = collectErrors(page);
  await waitNoRecording(request);
  const list = () =>
    call<{ traces?: { id: string; startup?: string[] }[] }>(request, rpc("TraceService", "ListTraces")).then(
      (r) => r.traces ?? [],
    );
  const old = new Set((await list()).map((t) => t.id));

  const region = await openSettings(page, kcm);
  const pause = page.getByRole("alert").filter({ hasText: "ブレークポイントで長く止めるとき" });
  // 期限が効くのは、リースの更新の途中で止めたときと、更新が届かないとき（#966）。
  await expect(pause).toContainText("次の更新を待っているあいだに止めたときは、期限より長く止めても動き続けます。");
  const rows = (await pause.getByRole("listitem").allInnerTexts()).map((t) => /^--(\S+): .*→ (\S+)$/.exec(t.trim()));
  expect(rows.length).toBeGreaterThan(0);
  await pause.getByRole("button", { name: "リースの期間を延ばす値を入れる" }).click();
  for (const m of rows) {
    await expect(page.getByLabel(`--${m?.[1]} の値`, { exact: true })).toHaveValue(m?.[2] ?? "");
  }
  await region.getByRole("checkbox", { name: "起動を最初から記録する" }).check();
  await rebuildOnPage(region);
  // 起動時に読んだ値の書き方は、入れた値と違うことがある（3000s と 50m0s）ので、デフォルト値から変わったことを見る。
  const flags = new Map((await getSettings(request, kcm)).flags.map((f) => [f.name, f]));
  for (const [, name = "", value = ""] of rows as RegExpExecArray[]) {
    expect(flags.get(name)?.value).toBe(value);
    await expect(flagLoadedCell(flagRow(page, name))).not.toHaveText(flags.get(name)?.default ?? "");
    await expect(flagLoadedCell(flagRow(page, name))).toHaveText(/\d/);
  }

  // 起動の記録が1つ増え、ビルドし直したコンポーネントだけを記録している。
  await waitNoRecording(request);
  const added = (await list()).filter((t) => !old.has(t.id));
  expect(added.map((t) => t.startup ?? [])).toEqual([[kcm]]);
  await page.goto(`/traces/${encodeURIComponent(added[0].id)}`);
  const progress = page.getByRole("region", { name: "コンポーネントごとの最後のステップ" });
  await expect(progress).toContainText(kcm);
  expect(errors).toEqual([]);
});

test("[63] コンポーネントが受け取れない値は、ビルドの前に知らせ、起動に失敗したら原因を同じページに出す", async ({
  page,
  request,
}) => {
  test.setTimeout(3 * rebuildTimeoutMs);
  await waitNoRecording(request);
  const list = () =>
    call<{ traces?: { id: string }[] }>(request, rpc("TraceService", "ListTraces")).then((r) => r.traces ?? []);
  const old = new Set((await list()).map((t) => t.id));
  const region = await openSettings(page, kcm);
  const button = region.getByRole("button", { name: "ビルドし直す" });
  // 数の入力に文字を入れると、ビルドし直せず、理由が出る。
  const syncs = page.getByLabel("--concurrent-deployment-syncs の値", { exact: true });
  const original = await syncs.inputValue();
  await syncs.fill("abc");
  await expect(region.getByText("整数を入れてください（例: 5）")).toBeVisible();
  await expect(region.getByLabel("受け取れない値")).toContainText("--concurrent-deployment-syncs");
  await expect(button).toBeDisabled();
  await syncs.fill(original);
  await expect(button).toBeEnabled();

  // 書き方は合っているが、起動のときに断られる値。ビルドは終わり、起動に失敗する。
  await page.getByLabel("--authorization-kubeconfig の値", { exact: true }).fill("/no/such/kubeconfig");
  await region.getByRole("checkbox", { name: "起動を最初から記録する" }).check();
  await pressRebuild(region);
  await expect(button).toBeDisabled();
  await expect(region.getByLabel("進行中の操作")).toContainText("終わるまで、ビルドし直せません。");
  const failure = region.getByRole("alert", { name: "ビルドし直しの失敗" });
  await expect(failure).toContainText("ビルドは終わりましたが、起動し直せませんでした。", {
    timeout: rebuildTimeoutMs,
  });
  // 渡した値は、最後のビルドの指定になっている。
  await expect(region.getByLabel("変えた値")).toContainText("最後のビルドの指定から変えた値はありません。");
  // 原因は、このページの上に、日本語の理由とログで出る。
  const cause = page.getByRole("alert").filter({ has: page.getByLabel("失敗の種類") });
  await expect(cause.getByRole("region", { name: "最後のログ" })).toContainText("/no/such/kubeconfig");
  // ログは起動オプションの名前を書かずに値だけを書くが、変えた起動オプションと結び付けて出す。
  await expect(
    cause.getByRole("group", { name: "--authorization-kubeconfig=/no/such/kubeconfig とログの行" }),
  ).toContainText("と関係がありそうなエラーの行がありました。");

  // 失敗した起動の記録は、トレースのページでも一覧でも「完了」ではなく「起動に失敗」と出す（#1040）。
  await waitNoRecording(request);
  const added = (await list()).filter((t) => !old.has(t.id));
  expect(added).toHaveLength(1);
  const path = `/traces/${encodeURIComponent(added[0].id)}`;
  await page.goto(path);
  await expect(page.getByLabel("記録の状態")).toHaveText(/^起動に失敗/);
  await page.goto("/traces");
  const card = page.getByRole("listitem").filter({ has: page.locator(`a[href="${path}"]`) });
  await expect(card.getByLabel("記録の状態")).toHaveText("起動に失敗");
});

test("[53] ほかの操作の途中は起動を始められず、開いていた確認は、終わったあとに確かめ直すまで起動できない", async ({
  page,
  request,
}) => {
  test.setTimeout(3 * rebuildTimeoutMs);
  const errors = collectErrors(page);
  await openOverview(page);
  const controls = page.getByRole("region", { name: "クラスタの操作" });
  await controls.getByRole("button", { name: "クラスタを起動", exact: true }).click();
  const dialog = page.getByRole("dialog", { name: "起動の前の確認" });
  const start = dialog.getByRole("button", { name: "この内容で起動" });
  await expect(start).toBeEnabled();

  // 確認を開いたまま、別の画面でビルドし直したのと同じ操作を始める。
  await callWhenIdle(
    request,
    rpc("ClusterService", "RebuildComponent", { component: kcm, settings: before, edit: "" }),
  );
  await expect(dialog.getByRole("alert", { name: "別の操作が進行中です" })).toContainText(
    "コンポーネントのビルドし直しが進行中です。",
  );
  await expect(start).toBeDisabled();
  const again = dialog.getByRole("alert", { name: "この確認を開いているあいだに、別の操作がありました" });
  await expect(again).toBeVisible({ timeout: rebuildTimeoutMs });
  await expect(start).toBeDisabled();
  await again.getByRole("button", { name: "内容を確かめた" }).click();
  await expect(start).toBeEnabled();
  await dialog.getByRole("button", { name: "起動しない" }).click();
  await expect(dialog).toBeHidden();

  // 途中のあいだは、クラスタの操作のボタンをどれも押せず、理由が出ている。
  await callWhenIdle(
    request,
    rpc("ClusterService", "RebuildComponent", { component: kcm, settings: before, edit: "" }),
  );
  await expect(controls.getByLabel("進行中の操作")).toContainText(
    "クラスタの起動、停止、データの初期化は始められません。",
  );
  for (const name of ["クラスタを起動", "クラスタを停止", "データを初期化"]) {
    await expect(controls.getByRole("button", { name, exact: true })).toBeDisabled();
  }
  await expect
    .poll(async () => settledRunning(await clusterStatus(request), components), { timeout: rebuildTimeoutMs })
    .toBe(true);
  expect(errors).toEqual([]);
});
