// 記録の途中と、ブレークポイントで止まっているあいだの画面と、設定値、ディスク、読む画面のうち、ほかのファイルにないものを、
// 本物の kaidoku-dev で確かめる。名前の頭の [番号] は、画面と操作の一覧の番号。足したものは、失敗したときも最後に戻す。
import { expect, test, type Page } from "@playwright/test";
import { clickGutter, editorIn, gutterMarks, readCenter, sideTab, stopSource } from "../e2e/tests/readScreen";
import { call, cleanUp, statuses, stopRecording, submit } from "./support/api";
import { ensureClusterRunning, waitRunning } from "./support/cluster";
import { openSettings, rebuildOnPage, rebuildTimeoutMs } from "./support/component";
import {
  deleteDeployments,
  etcdTxnFn,
  firstStepOf,
  lineBreakpointIds,
  releaseBreakpoints,
  releaseLineBreakpoints,
  signalComponent,
  stoppedComponents,
  submitAndWait,
  syncDeploymentFile,
  syncDeploymentFn,
  topArgText,
  traceUrl,
  waitNoRecording,
  waitStopMatching,
} from "./support/detail";
import { addProbe, componentSelect, locationInput, openFinishedTrace, setBreakpoint } from "./support/detailPage";
import { startTimeoutMs } from "./support/env";
import { cleanupKubeconfig, kubectl } from "./support/kubectl";
import { deployment } from "./support/manifests";
import { collectErrors, testName } from "./support/page";
import { goplsTimeoutMs } from "./support/source";
import { chooseOperation, openKind, pressSubmit, replaceEditorLine, submitResult } from "./support/submit";
import { getTrace, recording } from "./support/trace";
import { diskVersions } from "./support/versions";
import { rpc } from "./support/rpc";

const kcm = "kube-controller-manager";
const deploymentKind = "apps/v1 Deployment";

/** syncDeployment から毎回呼ばれる関数。 */
const helperFn = "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).getReplicaSetsForDeployment";

/** このファイルで作った Deployment。最後に kubectl で消す。 */
const created: string[] = [];

function newName(what: string): string {
  const name = testName(what);
  created.push(name);
  return name;
}

test.beforeEach(async ({ request }) => {
  await ensureClusterRunning(request);
  await waitNoRecording(request);
});

test.afterAll(() => {
  deleteDeployments(created);
  cleanupKubeconfig();
});

/** 送信のページを、名前だけ変えた Deployment を作成で送れるところまで進める。 */
async function prepareSubmit(page: Page, name: string): Promise<void> {
  await openKind(page, deploymentKind);
  await replaceEditorLine(page, /^\s*name:\s*web$/, `name: ${name}`);
  await chooseOperation(page, "作成");
}

const sendButton = (page: Page) =>
  page.getByRole("form", { name: "送信" }).getByRole("button", { name: "送信", exact: true });

test("[134][136] トレースの一覧で記録を始めて終えると、終わった理由が出る", async ({ page, request }) => {
  const errors = collectErrors(page);
  await page.goto("/traces");
  const region = page.getByRole("region", { name: "画面の外から送るときの記録" });
  try {
    await region.getByRole("button", { name: "記録を始める" }).click();
    const link = region.getByRole("link", { name: "記録中のトレースを見る" });
    await expect(link).toBeVisible({ timeout: 60_000 });
    const { traceId = "" } = await recording(request);
    expect(traceId).not.toBe("");
    await expect(link).toHaveAttribute("href", traceUrl(traceId));
    const name = newName("outside");
    kubectl(["apply", "-f", "-"], deployment(name));
    await region.getByRole("button", { name: "記録を終える" }).click();
    const note = region.getByLabel("記録が終わった理由");
    await expect(note).toContainText(`トレース ${traceId}`, { timeout: 60_000 });
    await expect(note).toContainText("記録を終える操作をしたか、オーバーヘッドの測定が終わったためです。");
    await expect(note).not.toContainText("エラーが起きた");
    await openFinishedTrace(page, traceId);
  } finally {
    await stopRecording(request);
  }
  expect(errors).toEqual([]);
});

test("[123][136][119] 記録が終わるまで次の送信を待たせ、同じ名前の作成が失敗した理由を出す", async ({ page }) => {
  test.setTimeout(15 * 60_000);
  const name = newName("twice");
  await prepareSubmit(page, name);
  await pressSubmit(page, "作成");
  // 記録の途中は送れない。どのトレースに入るからかを出す。
  await expect(page.getByLabel("記録の状態", { exact: true })).toContainText(
    "続けて送ると同じトレースに入るので、記録が終わるまで送信を待ちます。",
  );
  await expect(sendButton(page)).toBeDisabled();
  await expect(sendButton(page)).toBeEnabled({ timeout: 5 * 60_000 });
  await expect(page.getByLabel("記録が終わった理由").first()).toContainText(
    /新しいステップが10秒以上届かなかったため|記録の上限の2分に達したため/,
  );

  // 同じものをもう一度作ると、kube-apiserver が断る。
  await sendButton(page).click();
  const failure = page.getByRole("alert", { name: "送信の失敗" });
  await expect(failure).toBeVisible({ timeout: 60_000 });
  await expect(failure).toContainText(name);
  await expect(failure).toContainText(/already exists|すでに/);
  await expect(submitResult(page)).toHaveCount(0);
  // 失敗した送信の記録にも移れる。
  await failure.getByLabel("失敗した送信の記録").getByRole("link").click();
  await expect(page).toHaveURL(/\/traces\/.+/);
});

test("[120] etcd がブレークポイントで止まっているあいだに送ると、待っている理由を出す", async ({
  page,
  context,
  request,
}) => {
  test.setTimeout(15 * 60_000);
  const errors = collectErrors(page);
  const name = newName("held");
  await prepareSubmit(page, name);
  await expect(sendButton(page)).toBeEnabled();
  const other = await context.newPage();
  try {
    await setBreakpoint(other, "etcd", etcdTxnFn);
    // リースの更新などの書き込みで、送る前に止まることがある。どちらでも、送信は etcd で待つ。
    await sendButton(page).click();
    const reason = page.getByRole("status", { name: "送信を待っている理由" });
    await expect(reason).toContainText("etcd がブレークポイントで止まっています。", { timeout: 60_000 });
    await expect(reason.getByRole("link", { name: "ブレークポイントのページ（新しいタブ）" })).toHaveAttribute(
      "href",
      "/breakpoints",
    );
  } finally {
    // 長く止めるとリーダーを失うので、見たらすぐに外して動かす。
    await releaseBreakpoints(request, "etcd", etcdTxnFn);
    await other.close();
  }
  await expect(submitResult(page).getByRole("heading", { name: "作成しました" })).toBeVisible({ timeout: 2 * 60_000 });
  await waitNoRecording(request);
  await waitRunning(request);
  expect(errors).toEqual([]);
});

test("[103][104][100][150] 記録の途中に読めない式の定義を足すと理由を出し、「直す」で直せる", async ({
  page,
  request,
}) => {
  test.setTimeout(15 * 60_000);
  const errors = collectErrors(page);
  const id = testName("wrong-expr");
  const { traceId = "" } = await call<{ traceId?: string }>(request, rpc("TraceService", "StartRecording"));
  try {
    await page.goto(`/components/${kcm}/probes`);
    await addProbe(page, id, helperFn, [["wrong", "d.NoSuchField"]]);
    await expect(page.getByRole("status")).toHaveText(`${id} を足しました。`);
    const note = page.getByRole("alert", { name: "反映できなかった変更" });
    await expect(note).toContainText("記録の途中のトレースに反映できなかったものがあります。");
    await expect(note).toContainText(/次の定義は観測していません。|次の値は取り出していません。/);
    // 元のエラー（英語）は閉じてあり、押すと読める。
    const detail = note.locator("details pre");
    await expect(detail).toBeHidden();
    await note.locator("summary").click();
    await expect(detail).toContainText("NoSuchField");

    // 「直す」を押すと、足した内容がフォームに入る。式を直すと、通知は消える。
    const item = page.getByRole("listitem", { name: id, exact: true });
    await item.getByRole("button", { name: `${id} を直す` }).click();
    const form = page.getByRole("form", { name: "観測する箇所を足す" });
    await expect(form.getByLabel("ID", { exact: true })).toHaveValue(id);
    await expect(form.getByLabel("関数", { exact: true })).toHaveValue(helperFn);
    await expect(form.getByLabel("取り出す値 1 の式")).toHaveValue("d.NoSuchField");
    await form.getByLabel("取り出す値 1 の名前").fill("name");
    await form.getByLabel("取り出す値 1 の式").fill("d.ObjectMeta.Name");
    await form.getByRole("button", { name: "足す", exact: true }).click();
    await expect(page.getByRole("status")).toHaveText(`${id} を足しました。`);
    await expect(note).toHaveCount(0);

    // 直したあとの処理は、同じ記録に入る。
    const name = newName("fixed-probe");
    await submit(request, "create", deployment(name, 1));
    await expect
      .poll(
        async () => {
          const res = await call<{ trace?: { steps?: { probe?: string; extracted?: Record<string, string> }[] } }>(
            request,
            rpc("TraceService", "GetTrace", { id: traceId, includeUnrelated: true }),
          );
          return res.trace?.steps?.some((s) => s.probe === id && s.extracted?.name === name) ?? false;
        },
        { timeout: 2 * 60_000, intervals: [2_000] },
      )
      .toBe(true);
  } finally {
    await stopRecording(request);
    await cleanUp(request, rpc("ProbeService", "RemoveProbe", { component: kcm, id }));
  }
  expect(errors).toEqual([]);
});

test("記録の途中にビルドし直したコンポーネントは記録に入らないことを、押す前と、トレースに出す", async ({
  page,
  request,
}) => {
  test.setTimeout(rebuildTimeoutMs + 5 * 60_000);
  const errors = collectErrors(page);
  const scheduler = "kube-scheduler";
  const region = await openSettings(page, scheduler);
  await expect(page.getByLabel("記録への影響")).toHaveCount(0);
  const { traceId = "" } = await call<{ traceId?: string }>(request, rpc("TraceService", "StartRecording"));
  try {
    await expect(page.getByLabel("記録への影響")).toContainText("この記録には入りません");
    await rebuildOnPage(region);
  } finally {
    await stopRecording(request);
    await waitRunning(request);
  }
  await page.goto(traceUrl(traceId));
  const note = page.getByRole("alert").filter({ hasText: "途中から記録に入っていないコンポーネントがあります" });
  await expect(note).toContainText(scheduler);
  await expect(page.getByRole("listitem", { name: `${scheduler} の起動し直し` })).toContainText(
    "新しいプロセスのステップは、このトレースに入っていません",
  );
  expect(errors).toEqual([]);
});

test("コンポーネントが1つ終わっていても、飛ばして記録を始め、飛ばしたことを記録の途中とトレースに出す", async ({
  page,
  request,
}) => {
  test.setTimeout(startTimeoutMs + 5 * 60_000);
  const errors = collectErrors(page);
  const scheduler = "kube-scheduler";
  const traceIds: string[] = [];
  try {
    expect(signalComponent(scheduler, "KILL")).not.toEqual([]);
    await expect
      .poll(async () => (await statuses(request)).find((s) => s.component === scheduler)?.state, { timeout: 60_000 })
      .toBe("failed");
    await page.goto("/traces");
    const region = page.getByRole("region", { name: "画面の外から送るときの記録" });
    // 前は、1回目と2回目でエラーが違った（#1053）ので、2回始める。
    for (const round of ["first", "second"]) {
      await region.getByRole("button", { name: "記録を始める" }).click();
      await expect(region).toContainText(
        `記録を始めたとき、${scheduler} のプロセスは終わっていたので、飛ばして記録を始めました。`,
        { timeout: 60_000 },
      );
      const { traceId = "" } = await recording(request);
      expect(traceId).not.toBe("");
      traceIds.push(traceId);
      kubectl(["apply", "-f", "-"], deployment(newName(`exited-${round}`), 0));
      await region.getByRole("button", { name: "記録を終える" }).click();
      await expect(region.getByLabel("記録が終わった理由")).toContainText(`トレース ${traceId}`, { timeout: 60_000 });
    }
  } finally {
    await stopRecording(request);
    // 「残して起動」で、終わったコンポーネントを戻す。
    await ensureClusterRunning(request);
  }
  for (const id of traceIds) {
    const { steps = [] } = await getTrace(request, id, true);
    expect(steps.some((s) => s.component === kcm)).toBe(true);
    expect(steps.some((s) => s.component === scheduler)).toBe(false);
    await page.goto(traceUrl(id));
    await expect(
      page.getByRole("alert").filter({ hasText: "記録を始めたときに終わっていたコンポーネントがあります" }),
    ).toContainText(scheduler);
  }
  expect(errors).toEqual([]);
});

test("[180][181][175][177] 読む画面のブレークポイントのタブで止め、止まった所のソースを読んでから続ける", async ({
  page,
  request,
}) => {
  test.setTimeout(20 * 60_000);
  const errors = collectErrors(page);
  const first = await submitAndWait(request, newName("read-stop"));
  const step = await firstStepOf(request, first.id, "kcm-deployment-sync");
  await page.goto(`${traceUrl(first.id)}/read/${encodeURIComponent(step.id)}`);
  const center = readCenter(page);
  await expect(editorIn(center)).toBeVisible();

  // パネルを広げると、横のパネルのほうが広くなり、戻すと元の幅になる。
  const width = async () => (await center.boundingBox())?.width ?? 0;
  const before = await width();
  await page.getByRole("button", { name: "パネルを広げる" }).click();
  await expect.poll(width).toBeLessThan(before - 50);
  await page.getByRole("button", { name: "パネルを元の大きさに戻す" }).click();
  await expect.poll(async () => Math.abs((await width()) - before)).toBeLessThan(5);

  // 変数のタブで、呼び出し元の関数に替えると、その関数だけが開く。
  const frames = page.getByRole("region", { name: "スタックと変数", exact: true }).locator("ol > li");
  await expect(frames.first()).toHaveAttribute("aria-current", "true");
  await frames.nth(1).getByRole("button").first().click();
  await expect(frames.nth(1)).toHaveAttribute("aria-current", "true");
  await expect(frames.first()).not.toHaveAttribute("aria-current", "true");
  // すぐ外側は、コンパイラが作った関数でソースがないので、真ん中には理由が出る。ソースのある関数に戻してから続ける。
  await expect(center).toContainText("この関数はコンパイラが作ったものなので、ソースコードはありません。");
  await frames.first().getByRole("button").first().click();
  await expect(frames.first()).toHaveAttribute("aria-current", "true");
  await expect(editorIn(center)).toBeVisible();

  try {
    await page.getByRole("tab", { name: "ブレークポイント" }).click();
    await page.getByRole("button", { name: "ブレークポイントを置く", exact: true }).click();
    const form = page.getByRole("dialog").getByRole("form", { name: "ブレークポイントを置く" });
    await componentSelect(form).selectOption(kcm);
    await locationInput(form).fill(syncDeploymentFn);
    await form.getByRole("button", { name: "置く" }).click();
    await expect(page.getByRole("list", { name: "置いたブレークポイント" })).toContainText(syncDeploymentFn);

    const name = newName("read-stopped");
    await submit(request, "create", deployment(name, 1));
    await waitStopMatching(request, kcm, (stack) => topArgText(stack, "key").includes(`default/${name}`));
    const stop = page.getByRole("listitem", { name: `止まっている ${kcm}` });
    await expect(stop).toBeVisible();
    const stack = stop.getByRole("list", { name: `${kcm} のスタック` });
    await stack
      .getByRole("button", { name: /syncDeployment/ })
      .first()
      .click({ timeout: 60_000 });
    const source = page.getByRole("region", { name: "止まったところのソース" });
    const show = stack.getByRole("button", { name: "この関数のコードを表示する" });
    if (await show.isVisible()) {
      await show.click();
    }
    await expect(source.getByLabel("表示しているコード")).toContainText("syncDeployment");
    await expect(editorIn(source)).toBeVisible();

    // ステップのコードに戻り、続ける。
    await source.getByRole("button", { name: "ステップのコードに戻る" }).click();
    await expect(source).toHaveCount(0);
    await expect(editorIn(center)).toBeVisible();
    await stop.getByRole("button", { name: "続ける" }).click();
    await expect(page.getByRole("alert", { name: "操作の失敗" })).toHaveCount(0);
  } finally {
    await releaseBreakpoints(request, kcm, syncDeploymentFn);
    await waitNoRecording(request);
    await waitRunning(request);
  }
  expect(errors).toEqual([]);
});

test("読む画面で行番号の左を押して止めると、止まった行のコードと変数が自動で開き、もう一度押すと外れて動き出す", async ({
  page,
  request,
}) => {
  test.setTimeout(20 * 60_000);
  const errors = collectErrors(page);
  const first = await submitAndWait(request, newName("gutter"));
  const step = await firstStepOf(request, first.id, "kcm-deployment-sync");
  await page.goto(`${traceUrl(first.id)}/read/${encodeURIComponent(step.id)}`);
  const center = readCenter(page);
  await expect(editorIn(center)).toBeVisible();
  const notes = center.getByRole("group", { name: "行番号の左のブレークポイント" });
  await expect(notes).toContainText("行番号の左を押すと");

  // syncDeployment の中で、送ったオブジェクトの名前を読む行。Monaco は空白を U+00A0 で描くが、clickGutter が直してから比べる。
  const line = /cache\.SplitMetaNamespaceKey\(key\)/;
  const stopped = stopSource(page);
  try {
    await expect(sideTab(page, "変数")).toHaveAttribute("aria-selected", "true");
    await clickGutter(center, line, "SplitMetaNamespaceKey");
    await expect(gutterMarks(center, "set")).toBeVisible();
    await expect(notes.getByRole("status")).toContainText("処理がここを通ると");
    expect(await lineBreakpointIds(request, kcm, syncDeploymentFile)).toHaveLength(1);

    const name = newName("gutter-stop");
    await submit(request, "create", deployment(name, 1));
    await waitStopMatching(request, kcm, (stack) => topArgText(stack, "key").includes(`default/${name}`));

    // 何も押さなくても、止まった行のコードと「ブレークポイント」のタブが出て、止まった関数の変数が開く。
    await expect(stopped.getByLabel("表示しているコード")).toContainText("syncDeployment");
    await expect(gutterMarks(stopped, "stopped")).toBeVisible();
    await expect(sideTab(page, "ブレークポイント")).toHaveAttribute("aria-selected", "true");
    const stack = page.getByRole("list", { name: `${kcm} のスタック` });
    await expect(stack.locator('li[aria-current="true"]')).toContainText(`default/${name}`);

    // 戻ると、読んでいた場所とタブに戻り、止まっていることは通知に残る。通知のボタンで、もう一度出せる。
    await stopped.getByRole("button", { name: "ステップのコードに戻る" }).click();
    await expect(stopped).toHaveCount(0);
    await expect(editorIn(center)).toBeVisible();
    await expect(sideTab(page, "変数")).toHaveAttribute("aria-selected", "true");
    await page.getByRole("button", { name: `${kcm} の止まった行を表示する` }).click();
    await expect(gutterMarks(stopped, "stopped")).toBeVisible();

    // 止まった行でブレークポイントを外すと、動き出して、読んでいた場所に戻る。
    await clickGutter(stopped, line, "SplitMetaNamespaceKey");
    await expect(stopped).toHaveCount(0);
    await expect(editorIn(center)).toBeVisible();
    await expect(gutterMarks(center, "set")).toHaveCount(0);
    expect(await lineBreakpointIds(request, kcm, syncDeploymentFile)).toEqual([]);
    await expect.poll(() => stoppedComponents(request)).not.toContain(kcm);
  } finally {
    await releaseLineBreakpoints(request, kcm, syncDeploymentFile);
    await waitNoRecording(request);
    await waitRunning(request);
  }
  expect(errors).toEqual([]);
});

test("読む画面でソースを書き換えている途中に止まっても、コードは替わらず、通知のボタンで表示できる", async ({
  page,
  request,
}) => {
  test.setTimeout(20 * 60_000);
  const errors = collectErrors(page);
  const first = await submitAndWait(request, newName("edit-stop"));
  const step = await firstStepOf(request, first.id, "kcm-deployment-sync");
  await page.goto(`${traceUrl(first.id)}/read/${encodeURIComponent(step.id)}`);
  const center = readCenter(page);
  const stopped = stopSource(page);
  const editing = center.getByRole("switch", { name: "ソースを書き換える" });
  await expect(center.getByRole("group", { name: "行番号の左のブレークポイント" })).toContainText("行番号の左を押すと");
  try {
    await clickGutter(center, /cache\.SplitMetaNamespaceKey\(key\)/, "SplitMetaNamespaceKey");
    await expect(gutterMarks(center, "set")).toBeVisible();
    await editing.setChecked(true);

    const name = newName("edit-stopped");
    await submit(request, "create", deployment(name, 1));
    await waitStopMatching(request, kcm, (stack) => topArgText(stack, "key").includes(`default/${name}`));
    const notice = page.getByRole("status", { name: "コードを出していない止まったコンポーネント" });
    await expect(notice).toContainText("ソースを書き換えている途中なので、自動では表示していません。");
    await expect(stopped).toHaveCount(0);
    await expect(sideTab(page, "変数")).toHaveAttribute("aria-selected", "true");

    await notice.getByRole("button", { name: `${kcm} の止まった行を表示する` }).click();
    await expect(gutterMarks(stopped, "stopped")).toBeVisible();
    await stopped.getByRole("button", { name: "ステップのコードに戻る" }).click();
    await expect(editing).toBeChecked();
  } finally {
    await releaseLineBreakpoints(request, kcm, syncDeploymentFile);
    await waitNoRecording(request);
    await waitRunning(request);
  }
  expect(errors).toEqual([]);
});

test("[94] 読む画面のソースに、字句ごとの色が付く", async ({ page, request }) => {
  const errors = collectErrors(page);
  const trace = await submitAndWait(request, newName("colors"));
  const step = await firstStepOf(request, trace.id, "kcm-deployment-sync");
  await page.goto(`${traceUrl(trace.id)}/read/${encodeURIComponent(step.id)}`);
  const tokens = editorIn(readCenter(page)).locator(".view-line span span");
  await expect
    .poll(async () => new Set(await tokens.evaluateAll((els) => els.map((el) => getComputedStyle(el).color))).size, {
      timeout: goplsTimeoutMs,
    })
    .toBeGreaterThanOrEqual(4);
  expect(errors).toEqual([]);
});

test("[58][64][65] 設定値を説明の文字で絞り込み、モーダルで定義と、使っている箇所を開く", async ({ page }) => {
  test.setTimeout(15 * 60_000);
  const errors = collectErrors(page);
  const flag = "concurrent-deployment-syncs";
  const region = await openSettings(page, kcm);
  await region.getByRole("textbox", { name: "絞り込み" }).fill("deployment objects that are allowed to sync");
  await expect(region.getByLabel("表示している件数")).toHaveText(/ 件中 1 件$/);
  await page.getByRole("button", { name: `--${flag}`, exact: true }).click();
  const dialog = page.getByRole("dialog", { name: `--${flag}` });
  await expect(dialog).toContainText("--help の見出し");

  await dialog.getByRole("tab", { name: "定義" }).click();
  await expect(dialog.getByRole("link", { name: /deploymentcontroller\.go:\d+$/ }).first()).toBeVisible({
    timeout: goplsTimeoutMs,
  });
  await dialog.getByRole("tab", { name: "関連" }).click();
  const uses = dialog.getByRole("region").getByRole("link");
  await expect(uses.first()).toBeVisible({ timeout: goplsTimeoutMs });
  const [file = "", line = ""] = /([\w.-]+\.go):(\d+)$/.exec(await uses.first().innerText())?.slice(1) ?? [];
  await uses.first().click();
  await expect(page).toHaveURL(new RegExp(`/components/${kcm}/`));
  await expect(page.getByText(new RegExp(`${file.replaceAll(".", "\\.")}:${line}$`)).first()).toBeVisible();
  expect(errors).toEqual([]);
});

test("[226] 一覧にないスナップショットを開くと、理由を出す", async ({ page }) => {
  await page.goto("/snapshots/captures/check9-no-such-capture");
  await expect(page.getByRole("alert")).toContainText(
    "スナップショット check9-no-such-capture は一覧にありません。すでに消えているかもしれません。",
  );
});

test("[234] 使っているバージョンは、消せない理由が出て、選べない", async ({ page, request }) => {
  test.setTimeout(15 * 60_000);
  const errors = collectErrors(page);
  await page.goto("/disk");
  const table = page.getByRole("table", { name: "バージョンごとの使用量" });
  await expect(table).toBeVisible({ timeout: 5 * 60_000 });
  const versions = await diskVersions(request);
  await expect(table.getByRole("checkbox")).toHaveCount(versions.length);

  // 動いているコンポーネントのバージョンは、使っているものが出て、選べない。
  const used = versions.filter((v) => v.keep === "in-use");
  expect(used.map((v) => v.source)).toContain("kubernetes");
  const rows = table.getByRole("row");
  for (const v of used) {
    const row = rows.filter({ hasText: `${v.source} ${v.tags?.[0] ?? v.commit.slice(0, 12)}` });
    await expect(row.getByRole("checkbox")).toBeDisabled();
    await expect(row).toContainText("コンポーネントが使っているので、消せません");
  }

  const panel = page.getByRole("region", { name: "消えるもの" });
  await expect(panel).toContainText("上の表でバージョンを選ぶと、消えるものがここに出ます。");
  expect(errors).toEqual([]);
});
