// 読む画面でソースを書き換え、そのバージョンを残してビルドし直すこと（docs/decisions/0029-source-edit-versions.md）を、本物の
// kaidoku-dev で確かめる。kube-controller-manager の syncDeployment の先頭にログを出す行を1行足し、ビルドし直したあと、
// Deployment を送って、足したログが実行のログに出ること、トレースの見出しにそのバージョンが残ることを見る。続けて詳細ページで
// 設定値を1つ変えてビルドし直し、バージョンが重なったまま残ることを見る。
// 受入条件の「手元のソースコードにログを出す行を1行追加し、ビルドし直す」（01-cluster.scenario.ts では手で確かめる行）を、
// 読む画面の書き換えで行うもの。
// 最後に kube-controller-manager をバージョンを重ねずにビルドし直し、ほかのシナリオに書き換えを残さない。
import { expect, test, type APIRequestContext, type Page } from "@playwright/test";
import { editorIn, editorLines, readCenter } from "../e2e/tests/readScreen";
import { call, clusterStatus, settledRunning } from "./support/api";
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
import { deleteDeployments, firstStepOf, submitAndWait } from "./support/detail";
import { components, namePrefix } from "./support/env";
import { cleanupKubeconfig } from "./support/kubectl";
import { collectErrors, uniqueSuffix } from "./support/page";
import { lineAt } from "./support/lines";
import { rpc } from "./support/rpc";

const kcm = "kube-controller-manager";

/** Deployment の controller のファイル（v1.36.0）。 */
const controllerFile = "pkg/controller/deployment/deployment_controller.go";

/** syncDeployment の行（v1.36.0 の 589 行目）。バージョンを重ねていないかを OpenSource で見るときに開く行。 */
const syncDeploymentFuncLine = lineAt(589, 596);

/**
 * func (dc *DeploymentController) syncDeployment(ctx context.Context, key string) error { の行。Monaco Editor は空白を
 * 改行しない空白（U+00A0）で描くので、空白は \s で書く（07-read.scenario.ts と同じ）。
 */
const syncDeploymentSignature =
  /func\s\(dc\s\*DeploymentController\)\ssyncDeployment\(ctx\scontext\.Context,\skey\sstring\)\serror\s\{/;

/** バージョンを重ねたまま変える設定値（01-cluster.scenario.ts と同じ、動きに大きく響かないもの）。 */
const controllerFlag = "concurrent-deployment-syncs";

/** このファイルで作った Deployment の名前。最後に kubectl で消す。 */
const created: string[] = [];

test.afterAll(() => {
  deleteDeployments(created);
  cleanupKubeconfig();
});

/** kube-controller-manager が今のビルドに重ねているバージョンの ID（OpenSource の edit）。重ねていなければ空。 */
async function currentEdit(request: APIRequestContext): Promise<string> {
  const res = await call<{ edit?: string }>(
    request,
    rpc("SourceService", "OpenSource", {
      component: kcm,
      file: controllerFile,
      line: BigInt(syncDeploymentFuncLine),
    }),
  );
  return res.edit ?? "";
}

/**
 * kube-controller-manager を settings で、バージョンを重ねずにビルドし直し、終わってすべてが動くまで待つ。もうバージョンを重ねておらず、
 * 設定値も settings のままなら何もしない。
 */
async function rebuildWithoutEdit(request: APIRequestContext, settings: SettingsInput): Promise<void> {
  const restored = async () =>
    (await currentEdit(request)) === "" && sameSettings(currentSettings(await getSettings(request, kcm)), settings);
  if (await restored()) {
    return;
  }
  await callWhenIdle(request, rpc("ClusterService", "RebuildComponent", { component: kcm, settings, edit: "" }));
  await expect
    .poll(async () => (await restored()) && settledRunning(await clusterStatus(request), components), {
      timeout: rebuildTimeoutMs,
      intervals: [5_000, 15_000],
    })
    .toBe(true);
}

/** GetStatus の、kube-controller-manager の最後に成功したビルドに重ねたバージョンの ID。重ねていなければ空。 */
async function statusEdit(request: APIRequestContext): Promise<string> {
  const { components: states } = await clusterStatus(request);
  return states.find((s) => s.component === kcm)?.edit ?? "";
}

/** 読む画面の URL。 */
const readUrl = (traceId: string, stepId: string) =>
  `/traces/${encodeURIComponent(traceId)}/read/${encodeURIComponent(stepId)}`;

/** Deployment を1つ送り、そのトレースの syncDeployment（観測する箇所 kcm-deployment-sync）のステップを読む画面で開く。 */
async function openSyncDeployment(page: Page, request: APIRequestContext, name: string): Promise<string> {
  created.push(name);
  const trace = await submitAndWait(request, name);
  const step = await firstStepOf(request, trace.id, "kcm-deployment-sync");
  await page.goto(readUrl(trace.id, step.id));
  await expect(editorLines(readCenter(page))).toContainText(syncDeploymentSignature);
  return trace.id;
}

/** トレースの見出しの、コンポーネントごとのビルドに重ねたバージョンの ID。 */
async function traceEdits(request: APIRequestContext, traceId: string): Promise<Record<string, string>> {
  const res = await call<{ trace?: { header?: { edits?: Record<string, string> } } }>(
    request,
    rpc("TraceService", "GetTrace", { id: traceId }),
  );
  return res.trace?.header?.edits ?? {};
}

test("読む画面でログを出す行を1行足し、バージョンを残してビルドし直す", async ({ page, request }) => {
  // 2回のビルドし直しと、そのあいだの送信と記録を待つ。
  test.setTimeout(2 * rebuildTimeoutMs + 15 * 60_000);
  const errors = collectErrors(page);
  const suffix = uniqueSuffix();
  // 書き換える前の設定値。最後に、この設定値でバージョンを重ねずにビルドし直す。
  const before = currentSettings(await getSettings(request, kcm));
  expect(await currentEdit(request), "書き換える前はバージョンを重ねていない").toBe("");
  try {
    const saved = await editAndRebuild(page, request, suffix);
    await changeFlagKeepingEdit(page, request, saved);
  } finally {
    await rebuildWithoutEdit(request, before);
  }
  expect(errors).toEqual([]);
});

/** 読む画面で1行足してバージョンを残し、ビルドし直したあと、バージョンがビルドに入ったことを確かめる。残したバージョンの ID を返す。 */
async function editAndRebuild(page: Page, request: APIRequestContext, suffix: string): Promise<string> {
  const marker = `edit-${suffix}`;
  const note = `シナリオ ${suffix}`;

  // 1. 読む画面の真ん中のソースで「ソースを書き換える」を入れ、syncDeployment の先頭に1行足す。
  // klog は deployment_controller.go がもう import している。key を出して、どの送信のときの行かを見分ける。
  const firstTrace = await openSyncDeployment(page, request, `${namePrefix}edit-a-${suffix}`);
  const center = readCenter(page);
  await center.getByRole("switch", { name: "ソースを書き換える" }).check();
  await editorLines(center).locator(".view-line").filter({ hasText: syncDeploymentSignature }).first().click();
  await page.keyboard.press("End");
  await page.keyboard.press("Enter");
  await page.keyboard.insertText(`klog.InfoS("kaidoku scenario", "marker", "${marker}", "key", key)`);
  await expect(editorLines(center)).toContainText(
    new RegExp(`klog\\.InfoS\\("kaidoku\\sscenario",\\s"marker",\\s"${marker}"`),
  );

  // 2. 書き換えのグループにメモを入れ、「バージョンを残してビルドし直す」を押す。終わると「ビルドし直して、起動しました。」が出る。
  const edit = center.getByRole("group", { name: "書き換え" });
  await expect(edit).toContainText("書き換えた中身はまだバージョンに残していません。");
  await edit.getByRole("textbox", { name: "バージョンに付けるメモ（なくてもよい）" }).fill(note);
  await edit.getByRole("button", { name: "バージョンを残してビルドし直す" }).click();
  await expect(center.getByRole("status")).toHaveText("ビルドし直して、起動しました。", { timeout: rebuildTimeoutMs });
  await expect(center.getByRole("alert")).toHaveCount(0);
  // バージョンを残したので、まだ残していない書き換えのグループは消える。
  await expect(edit).toHaveCount(0);

  // 3. バージョンが残り、kube-controller-manager のビルドに重なっている。
  const { edits = [] } = await call<{ edits?: { id?: string; note?: string; files?: { path?: string }[] }[] }>(
    request,
    rpc("SourceEditService", "ListSourceEdits", { component: kcm }),
  );
  const saved = edits.find((e) => e.note === note);
  expect(saved?.id, `メモ「${note}」のバージョン`).toBeTruthy();
  const savedId = saved?.id ?? "";
  expect((saved?.files ?? []).map((f) => f.path)).toEqual([controllerFile]);
  await expect.poll(() => currentEdit(request), { timeout: rebuildTimeoutMs }).toBe(savedId);
  // 書き換える前に作ったトレースの見出しには、バージョンがない。
  expect(await traceEdits(request, firstTrace)).not.toHaveProperty(kcm);

  // 4. Deployment をもう1つ送る。足した行が動き、実行のログに出る。トレースの見出しに、そのバージョンが残る。
  const name = `${namePrefix}edit-b-${suffix}`;
  const secondTrace = await openSyncDeployment(page, request, name);
  expect(await traceEdits(request, secondTrace)).toMatchObject({ [kcm]: savedId });
  // 開き直した読む画面のソースも、バージョンの中身（足した行がある）になっている。
  await expect(editorLines(readCenter(page))).toContainText(`"${marker}"`);
  // 足した1行は、コミットのソースから書き換えた行として色が付き、その数が出る。
  await expect(
    readCenter(page).getByText("コミットのソースから書き換えた所に色を付けています（書き換えた行 1 行）。", {
      exact: true,
    }),
  ).toBeVisible();
  await expect(editorIn(readCenter(page)).locator(".view-overlays .kaidoku-edited-line")).toHaveCount(1);

  await page.goto(`/components/${kcm}/logs`);
  const lines = page.getByRole("list", { name: "ログの行" });
  await expect(
    lines
      .getByRole("listitem")
      .filter({ hasText: "kaidoku scenario" })
      .filter({ hasText: marker })
      .filter({
        hasText: `default/${name}`,
      }),
  ).not.toHaveCount(0, { timeout: 2 * 60_000 });

  // 5. 書き換えのバージョンのタブで、トレースを取ったバージョンの中にこのバージョンがあり、2つ目のトレースへのリンクが付いている（ADR 0029 の案3）。
  await page.goto(`/components/${kcm}/edits`);
  const traced = page.getByRole("region", { name: "トレースを取ったバージョン" });
  const card = traced.getByRole("article").filter({ hasText: note });
  await expect(card).toHaveCount(1);
  await expect(card.getByRole("link", { name: new RegExp(`/${name}$`) })).toHaveAttribute(
    "href",
    `/traces/${encodeURIComponent(secondTrace)}`,
  );
  return savedId;
}

/**
 * バージョンを重ねたまま、詳細ページで設定値を1つ変えてビルドし直す。RebuildComponent は前のバージョンを引き継がないので、画面が今のバージョンを
 * 渡して重ねたままにする（#634）。ビルドし直したあとも GetStatus の edit が同じバージョンで、変えた値が起動時に読まれている。
 */
async function changeFlagKeepingEdit(page: Page, request: APIRequestContext, savedId: string): Promise<void> {
  const flag = (await getSettings(request, kcm)).flags.find((f) => f.name === controllerFlag);
  expect(flag, `${kcm} に --${controllerFlag} がない`).toBeDefined();
  const next = String(Number(flag?.value ?? flag?.default ?? "5") + 1);
  expect(await statusEdit(request), "ビルドし直す前に重ねているバージョン").toBe(savedId);

  const region = await openSettings(page, kcm);
  await page.getByLabel(`--${controllerFlag} の値`, { exact: true }).fill(next);
  const changed = region.getByLabel("変えた値");
  await expect(changed).toContainText("1 件の値を変えています。");
  await expect(changed).toContainText("読む画面で書き換えたバージョンも重ねたままビルドし直します。");
  await rebuildOnPage(region);

  // 変えた値で起動し直し、バージョンは重なったまま。
  await expect(flagLoadedCell(flagRow(page, controllerFlag))).toHaveText(next);
  await expect
    .poll(async () => settledRunning(await clusterStatus(request), components) && (await statusEdit(request)), {
      timeout: rebuildTimeoutMs,
      intervals: [5_000, 15_000],
    })
    .toBe(savedId);
  expect(await currentEdit(request)).toBe(savedId);
}
