// ビルドし直しを伴う操作のうち、01-cluster と 08-edit にないものを、本物の kaidoku-dev で確かめる。名前の頭の [番号] は、
// 画面と操作の一覧の番号。kube-controller-manager だけをビルドし直し、終わったら、始める前の設定値で、書き換えのないビルドに戻す。
import { expect, test, type APIRequestContext, type Page } from "@playwright/test";
import { editorLines, readCenter } from "../e2e/tests/readScreen";
import { call, clusterStatus, settledRunning } from "./support/api";
import { ensureClusterRunning } from "./support/cluster";
import {
  callWhenIdle,
  currentSettings,
  flagLoadedCell,
  flagRow,
  getSettings,
  openSettings,
  rebuildOnPage,
  rebuildTimeoutMs,
  sameSettings,
  type SettingsInput,
} from "./support/component";
import { deleteDeployments, firstStepOf, submitAndWait, waitNoRecording } from "./support/detail";
import { components } from "./support/env";
import { GoalBox, openGoalPage, submitForGoal } from "./support/goals";
import { cleanupKubeconfig } from "./support/kubectl";
import { collectErrors, openOverview, testName } from "./support/page";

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
  await waitNoRecording(request);
  await goals.finish(request);
  // 始める前の設定値で、書き換えのないビルドに戻す。
  const failed = (await clusterStatus(request)).components.some((s) => s.component === kcm && s.buildError);
  const changed = !sameSettings(currentSettings(await getSettings(request, kcm)), before);
  if (failed || changed || (await buildEdit(request)) !== "") {
    await callWhenIdle(request, "RebuildComponent", { component: kcm, settings: before, edit: "" });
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

test("[187][56][17][78] ビルドが通らない書き換えをすると、誤りのファイルと行が画面に出て、前のビルドに戻せる", async ({
  page,
  request,
}) => {
  test.setTimeout(3 * rebuildTimeoutMs);
  const errors = collectErrors(page);
  const note = testName("broken");
  await editSyncDeployment(page, request, "check9NoSuchFunction()", note);
  // 書き換えた画面に、もとのファイルの名前と行で、コンパイルの誤りが出る。
  const wrong = /pkg\/controller\/deployment\/deployment_controller\.go:\d+:\d+\s*undefined: check9NoSuchFunction/;
  await expect(readCenter(page).getByRole("alert", { name: "ビルドし直しの失敗" })).toContainText(
    "ビルドし直しに失敗しました",
    { timeout: rebuildTimeoutMs },
  );
  await expect(readCenter(page).getByRole("list", { name: "コンパイルの誤り" })).toContainText(wrong);

  // コンポーネントのページと、全体図のパネルにも、ログを開かなくても出る。状態は「失敗」のまま、動いていることも書く。
  await page.goto(`/components/${kcm}`);
  const failure = page.getByRole("alert", { name: "ビルドの失敗" });
  await expect(failure).toContainText("前のビルドのプロセスが動き続けています");
  await expect(failure.getByRole("list", { name: "コンパイルの誤り" })).toContainText(wrong);
  await expect(page.getByLabel("状態", { exact: true })).toHaveText("失敗（前のビルドで動作中）");
  await openOverview(page);
  await page.goto(`/?component=${kcm}`);
  const panel = page.getByRole("dialog", { name: kcm });
  const inPanel = panel.getByRole("alert", { name: "ビルドの失敗" });
  await expect(inPanel.getByRole("list", { name: "コンパイルの誤り" })).toContainText(wrong);
  await panel.getByRole("link", { name: "ビルドのログを見る" }).click();
  await expect(page).toHaveURL(new RegExp(`/components/${kcm}/logs\\?kind=build$`));
  const log = page.getByRole("list", { name: "ログの行" });
  await expect(log).toContainText("undefined: check9NoSuchFunction");
  await expect(log).not.toContainText("/files/0.go:");

  // 前のビルドのプロセスが動き続けるので、送って記録できる。
  await submitAndWait(request, newName("after-broken"));

  // 残した書き換えは、トレースを取っていないほうに畳んで入り、開いて見られる。
  await page.goto(`/components/${kcm}/edits`);
  const untraced = page.getByRole("region", { name: /^トレースを取っていない(版|バージョン)$/ });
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
  await expect(page.getByRole("region", { name: new RegExp(`^${kcm} の(版|バージョン)$`) })).toBeVisible();
  expect(errors).toEqual([]);
});

test("[68][62] リースの期間を延ばす値を入れ、起動を最初から記録してビルドし直す", async ({ page, request }) => {
  test.setTimeout(3 * rebuildTimeoutMs);
  const errors = collectErrors(page);
  await waitNoRecording(request);
  const list = () =>
    call<{ traces?: { id: string; startup?: string[] }[] }>(request, "TraceService", "ListTraces").then(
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
