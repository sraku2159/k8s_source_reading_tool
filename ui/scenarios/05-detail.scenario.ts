// 受入条件「データの追跡とソースコードリーディング」のうち、区切り4（詳しい記録、スナップショット、ブレークポイント）と
// 観測する箇所の足し引き、追跡の負荷の行を、本物の kaidoku-dev を相手に画面で確かめる。
// 止めたコンポーネントは必ず続きを実行し、足したもの（ブレークポイント、詳しく記録する関数、観測する箇所）は最後に戻す。
// 外した観測する箇所は戻す（RestoreProbe）。どれも、ほかのシナリオが動くように、失敗したときも finally で戻す。
import { expect, test, type APIRequestContext, type Locator, type Page } from "@playwright/test";
import { call, submit, waitForTrace } from "./support/api";
import { waitRunning } from "./support/cluster";
import { sampleStates, statesOf } from "./support/component";
import {
  boxHasSnapshot,
  breakpointIds,
  deleteDeployments,
  etcdTxnFn,
  etcdTxnShort,
  firstStepOf,
  releaseBreakpoints,
  snapshotIds,
  snapshotWhileSubmitting,
  stepUrl,
  submitAndWait,
  submitSlowly,
  syncDeploymentFn,
  syncDeploymentShort,
  topArgText,
  traceUrl,
  tryCall,
  waitNoRecording,
  waitStopMatching,
} from "./support/detail";
import { components } from "./support/env";
import { cleanupKubeconfig, kubectl } from "./support/kubectl";
import { deployment } from "./support/manifests";
import { collectErrors, uniqueSuffix } from "./support/page";
import { openKind, openSendStep, replaceEditorLine } from "./support/submit";

const kcm = "kube-controller-manager";
const scheduler = "kube-scheduler";

/** このファイルで作った Deployment の名前。最後に kubectl で消す。 */
const created: string[] = [];

/** 送るオブジェクトの名前を作り、後で消すために覚える。 */
function newName(prefix: string): string {
  const name = `${prefix}-${uniqueSuffix()}`;
  created.push(name);
  return name;
}

test.afterAll(() => {
  deleteDeployments(created);
  cleanupKubeconfig();
});

/** kube-controller-manager の syncDeployment のステップ。スタックと関数の流れの2行で同じものを使う。 */
let syncStepCache: { traceId: string; stepId: string; name: string } | undefined;

/** Deployment を1つ送り、そのトレースの syncDeployment（観測する箇所 kcm-deployment-sync）のステップを返す。 */
async function deploymentSyncStep(request: APIRequestContext) {
  if (syncStepCache === undefined) {
    const name = newName("detail-sync");
    const trace = await submitAndWait(request, name);
    const step = await firstStepOf(request, trace.id, "kcm-deployment-sync");
    syncStepCache = { traceId: trace.id, stepId: step.id, name };
  }
  return syncStepCache;
}

/** ステップのページの、呼び出し元から順の関数の並び。 */
const callerFirstList = (page: Page) => page.getByRole("list", { name: "呼び出し元から順の関数" });

/** 関数の流れの、関数の行（aria-label が「関数 名前」）。行の中の HTML の作りには頼らない。 */
const frameItems = (scope: Locator) => scope.getByRole("listitem", { name: /^関数 / });

/**
 * 関数の流れのうち、主要な関数（折りたたまない行）の名前を順に返す。折りたたんだ関数を開く前に呼ぶ（開くと、
 * その中の関数の行も数に入る）。
 */
async function mainFrameNames(flow: Locator): Promise<string[]> {
  const items = frameItems(flow);
  await expect(items.first()).toBeVisible();
  const labels = await items.evaluateAll((els) => els.map((el) => el.getAttribute("aria-label") ?? ""));
  return labels.map((label) => label.replace(/^関数 /, ""));
}

/** frame の短い名前のフレームの「引数とローカル変数」を開く。値を読み終えるまでボタンは出ない。 */
async function openFrameValues(scope: Page | Locator, frame: string): Promise<void> {
  const button = scope.getByRole("button", { name: `${frame} の引数とローカル変数` }).first();
  await expect(button).toBeVisible({ timeout: 60_000 });
  await button.click();
}

/** 開いた値のうち、引数 name の行。 */
const argItem = (scope: Page | Locator, name: string) =>
  scope.getByRole("list", { name: "引数", exact: true }).first().getByRole("listitem", { name, exact: true });

/** トレースのページの、ステップの並びの行（スナップショットや起動し直しのマークも含む）。 */
const stepRows = (page: Page) => page.getByRole("list", { name: "ステップ", exact: true }).getByRole("listitem");

/** トレースのページの、kube-scheduler の binding の POST（DefaultBinder.Bind）のステップの行。 */
const bindRows = (page: Page) => stepRows(page).filter({ hasText: "defaultbinder.DefaultBinder.Bind" });

/** トレースのページの、コンポーネントを起動し直したマーク。 */
const restartMarks = (page: Page) => page.getByRole("listitem", { name: /の起動し直し$/ });

/** トレースを開き、記録が完了した表示になるまで待つ。 */
async function openFinishedTrace(page: Page, traceId: string): Promise<void> {
  await page.goto(traceUrl(traceId));
  await expect(page.getByLabel("記録の状態")).toHaveText(/^完了/, { timeout: 5 * 60_000 });
}

/** ブレークポイントのページで、component の location（関数の名前）にブレークポイントを置く。 */
async function setBreakpoint(page: Page, component: string, location: string): Promise<void> {
  await page.goto("/breakpoints");
  // 置くフォームはモーダルの中にある（#526）。
  await page.getByRole("button", { name: "ブレークポイントを置く" }).click();
  const form = page.getByRole("dialog").getByRole("form", { name: "ブレークポイントを置く" });
  const select = form.getByLabel("コンポーネント");
  await expect(select.locator("option", { hasText: component })).toHaveCount(1);
  await select.selectOption(component);
  await form.getByLabel("位置").fill(location);
  await form.getByRole("button", { name: "置く" }).click();
  await expect(page.getByRole("alert", { name: "操作の失敗" })).toHaveCount(0);
  await expect(page.getByRole("list", { name: "置いたブレークポイント" })).toContainText(location);
}

/** ブレークポイントのページで、component の location のブレークポイントを「外す」で外す。 */
async function clearBreakpointInUi(page: Page, request: APIRequestContext, component: string, location: string) {
  for (const id of await breakpointIds(request, component, location)) {
    await page.getByRole("button", { name: `ブレークポイント ${id} を外す` }).click();
    await expect(page.getByRole("listitem", { name: `ブレークポイント ${id}` })).toHaveCount(0);
  }
}

/** ブレークポイントのページの、止まっているコンポーネントがないことの表示。 */
async function expectNothingStopped(page: Page): Promise<void> {
  await expect(page.getByLabel("止まっているコンポーネント")).toHaveText("止まっているコンポーネントはありません", {
    timeout: 2 * 60_000,
  });
}

/** スナップショットの一覧の、id の行。 */
const snapshotItem = (page: Page, id: string) =>
  page
    .getByRole("list", { name: "スナップショット", exact: true })
    .getByRole("listitem", { name: `スナップショット ${id}` });

/** スナップショットの一覧から component のダンプを開き、goroutine の1つのスタックと、引数・ローカル変数を開く。 */
async function openDump(page: Page, snapshotId: string, component: string): Promise<void> {
  await page.goto("/snapshots");
  await snapshotItem(page, snapshotId)
    .getByRole("link", { name: `${component} のダンプの goroutine を見る` })
    .click();
  await expect(page.getByRole("heading", { name: `スナップショット ${snapshotId} の ${component}` })).toBeVisible();
  // 初めて開くときは、コンポーネントのコンテナのエージェントがダンプを開くので時間がかかる。
  await expect(page.getByLabel("goroutine の数")).toContainText("goroutine は", { timeout: 5 * 60_000 });
  await page
    .getByRole("list", { name: "goroutine", exact: true })
    .getByRole("button", { name: /^goroutine \d+ を開く$/ })
    .first()
    .click();
  const stack = page.getByRole("list", { name: /^goroutine \d+ のスタック$/ });
  await expect(stack).toBeVisible({ timeout: 2 * 60_000 });
  await stack
    .getByRole("button", { name: /の引数とローカル変数$/ })
    .first()
    .click();
  await expect(stack.getByRole("list", { name: /^(引数|ローカル変数)$/ }).first()).toBeVisible();
}

/** 観測する箇所のページの、足す定義のフォームに書いて「足す」を押す。 */
async function addProbe(page: Page, id: string, fn: string, extract: readonly [string, string][]): Promise<void> {
  const form = page.getByRole("form", { name: "観測する箇所を足す" });
  await form.getByLabel("ID", { exact: true }).fill(id);
  await form.getByLabel("関数", { exact: true }).fill(fn);
  await form.getByRole("radio", { name: "関数の入口" }).check();
  await form.getByLabel("ステップの種類", { exact: true }).fill("scenario-added");
  for (const [i, [name, expr]] of extract.entries()) {
    if (i > 0) {
      await form.getByRole("button", { name: "取り出す値を増やす" }).click();
    }
    await form.getByLabel(`取り出す値 ${i + 1} の名前`).fill(name);
    await form.getByLabel(`取り出す値 ${i + 1} の式`).fill(expr);
  }
  await form.getByRole("button", { name: "足す", exact: true }).click();
}

test("kube-controller-manager で Deployment を処理したステップを開く", async ({ page, request }) => {
  const errors = collectErrors(page);
  const { traceId, stepId, name } = await deploymentSyncStep(request);
  await page.goto(stepUrl(traceId, stepId));
  // ステップのページの見出しは「ID <ステップの ID> のステップ」（ui/src/pages/StepPage.tsx）。
  await expect(page.getByRole("heading", { name: `ID ${stepId} のステップ`, exact: true })).toBeVisible();
  await expect(page.getByLabel("ステップの概要")).toContainText(kcm);

  // スタックは呼び出し元から順に並び、最後がこのステップの関数（syncDeployment）。その前に呼び出し元の
  // DeploymentController の関数（worker、processNextWorkItem）がある。
  const names = await mainFrameNames(callerFirstList(page));
  expect(names.at(-1)).toBe(syncDeploymentShort);
  expect(names.slice(0, -1).some((n) => n.includes("(*DeploymentController)."))).toBe(true);

  // このステップの関数の引数とローカル変数。key は送った Deployment の workqueue のキー。
  await openFrameValues(page, syncDeploymentShort);
  await expect(argItem(page, "key")).toContainText(`default/${name}`);
  expect(errors).toEqual([]);
});

test("ステップの中の関数の流れを開く", async ({ page, request }) => {
  const errors = collectErrors(page);
  const { traceId, stepId } = await deploymentSyncStep(request);
  await page.goto(stepUrl(traceId, stepId));
  const flow = callerFirstList(page);
  // 主要な関数（Kubernetes のリポジトリの中の関数）は1つずつ行に出る。
  const names = await mainFrameNames(flow);
  expect(names).toContain(syncDeploymentShort);

  // 標準ライブラリと vendor の関数は折りたたまれ、クリックするとその中の関数が出る（goroutine の始まりの
  // runtime.goexit があるので、折りたたみは少なくとも1つある）。
  const folded = flow.getByRole("button", { name: /標準ライブラリと vendor の関数 \d+ 個/ }).first();
  await expect(folded).toHaveAttribute("aria-expanded", "false");
  await expect(flow.getByRole("list", { name: "折りたたんだ関数" })).toHaveCount(0);
  await folded.click();
  await expect(folded).toHaveAttribute("aria-expanded", "true");
  const inner = flow.getByRole("list", { name: "折りたたんだ関数" }).first();
  await expect(frameItems(inner).first()).toBeVisible();
  expect(errors).toEqual([]);
});

test("syncDeployment を詳しく記録する関数に指定して、Deployment を送信する", async ({ page, request }) => {
  const errors = collectErrors(page);
  const name = newName("detail-full");
  try {
    // 画面で syncDeployment を詳しく記録する関数に指定する（スナップショットを取る回数はデフォルトのまま）。
    await page.goto("/detailed-functions");
    // 指定するフォームはモーダルの中にある（#526）。
    await page.getByRole("button", { name: "関数を指定する" }).click();
    const form = page.getByRole("dialog").getByRole("form", { name: "詳しく記録する関数を指定する" });
    const select = form.getByLabel("コンポーネント");
    await expect(select.locator("option", { hasText: kcm })).toHaveCount(1);
    await select.selectOption(kcm);
    await form.getByLabel("関数", { exact: true }).fill(syncDeploymentFn);
    await form.getByRole("button", { name: "指定する" }).click();
    // 完了の文は #453 で「指定しました。スナップショットを取る回数は N です。」に変わった。前の文でも通るよう、
    // 共通の部分だけを見る。
    const done = page.getByRole("status");
    await expect(done).toContainText(`${syncDeploymentShort} を`);
    await expect(done).toContainText("指定しました。");
    const item = page.getByRole("listitem", { name: `${kcm} の ${syncDeploymentShort}` });
    await expect(item).toBeVisible();

    // 送信し、syncDeployment のステップを開く。いま見られるのは、観測した関数（syncDeployment）のフレームの値。
    const trace = await submitAndWait(request, name);
    const step = await firstStepOf(request, trace.id, "kcm-deployment-sync");
    await page.goto(stepUrl(trace.id, step.id));
    await openFrameValues(page, syncDeploymentShort);
    await expect(argItem(page, "key")).toContainText(`default/${name}`);

    // 元に戻す（画面の「外す」で外す）。
    await page.goto("/detailed-functions");
    await item.getByRole("button", { name: `${syncDeploymentShort} を外す` }).click();
    await expect(page.getByRole("status")).toHaveText(`${syncDeploymentShort} を外しました。`);
    await expect(item).toHaveCount(0);
  } finally {
    await tryCall(request, "DetailedFunctionService", "RemoveDetailedFunction", {
      component: kcm,
      function: syncDeploymentFn,
    });
  }
  expect(errors).toEqual([]);

  // まだ main にない部分（#372。fork で取るスナップショット）。指定は画面と API で持てるが、
  // 記録はまだ指定を使わず、観測した関数のフレームの値しか記録しない（eBPF の方式は呼び出し元のフレームの値を読まない）。
  // 手で確かめる手順（#372 が入ってから）:
  //   1. 詳しく記録する関数のページで、kube-controller-manager の syncDeployment を指定する。
  //   2. Deployment を送り、トレースの syncDeployment のステップを開く。
  //   3. 関数の流れの「すべてのフレーム」（呼び出し元の worker、processNextWorkItem なども）に「引数とローカル変数」が
  //      出ること。interface の値（ctx など）に具象型が「型 (具象型)」の形で出ること。ポインタ（dc など）を開くと、
  //      指す先の構造体のフィールドまで開け、syncDeployment の中で読んだ Deployment が *apps.Deployment として見えること。
  //   4. 外すと、次の送信からは観測した関数のフレームの値だけに戻ること。
  test.fixme(true, "#372: 詳しく記録する関数の全フレームの値（fork で取るスナップショット）はまだ画面で見られない");
});

test("ブラウザから syncDeployment にブレークポイントを設定して、Deployment を送信する", async ({ page, request }) => {
  test.setTimeout(30 * 60_000);
  const errors = collectErrors(page);
  const name = newName("detail-bp-sync");
  try {
    await waitNoRecording(request);
    await setBreakpoint(page, kcm, syncDeploymentFn);
    await submit(request, "create", deployment(name, 1));
    // ほかの Deployment の sync で止まったら続きを実行し、送ったものの sync で止まるのを待つ。
    await waitStopMatching(request, kcm, (stack) => topArgText(stack, "key").includes(`default/${name}`));

    // 止まった場所、スタック、値をその場で確かめる。
    const stop = page.getByRole("listitem", { name: `止まっている ${kcm}` });
    await expect(stop).toContainText(syncDeploymentFn);
    const stack = stop.getByRole("list", { name: `${kcm} のスタック` });
    await expect(stack).toBeVisible({ timeout: 60_000 });
    await openFrameValues(stack, syncDeploymentShort);
    await expect(argItem(stack, "key")).toContainText(`default/${name}`);

    // 続きを実行し、ブレークポイントを外す（その後の sync でまた止めないため）。
    await stop.getByRole("button", { name: "続ける" }).click();
    await clearBreakpointInUi(page, request, kcm, syncDeploymentFn);
    await expectNothingStopped(page);

    // 残りの処理が進み、トレースが最後（kube-scheduler の binding）まで表示される。
    const trace = await waitForTrace(request, name);
    await openFinishedTrace(page, trace.id);
    await expect(bindRows(page)).toHaveCount(1);
  } finally {
    await releaseBreakpoints(request, kcm, syncDeploymentFn);
    // 長く止めるとリーダーを失って起動し直すことがあるので、動いているのを確かめてから次に進む。
    await waitRunning(request);
  }
  expect(errors).toEqual([]);
});

test("ブラウザから etcd の `(*EtcdServer).Txn` にブレークポイントを設定して、Deployment を送信する", async ({
  page,
  request,
}) => {
  test.setTimeout(30 * 60_000);
  const errors = collectErrors(page);
  const name = newName("detail-bp-etcd");
  try {
    await waitNoRecording(request);
    await setBreakpoint(page, "etcd", etcdTxnFn);
    // etcd が止まると、送信の応答は続きを実行するまで返らないので、待たずに送る。
    // Txn はリースの更新などでも呼ばれるので、最初の止まりが送ったものの書き込みとは限らない（どれでも etcd の中で止まる）。
    const submitted = submitSlowly(request, name);
    await waitStopMatching(request, "etcd", () => true);

    // etcd の中で止まり、etcd のソースコード、スタック、値をその場で確かめる。
    const stop = page.getByRole("listitem", { name: "止まっている etcd" });
    await expect(stop).toContainText(etcdTxnFn);
    const stack = stop.getByRole("list", { name: "etcd のスタック" });
    await expect(stack).toBeVisible({ timeout: 60_000 });
    await stack
      .getByRole("button", { name: `${etcdTxnShort} のソースコード` })
      .first()
      .click();
    const source = stack.getByRole("region", { name: "ソースコード" }).first();
    await expect(source).toContainText("v3_server.go", { timeout: 60_000 });
    await expect(source).toContainText("Txn(");
    await openFrameValues(stack, etcdTxnShort);
    await expect(argItem(stack, "r")).toBeVisible();

    // 続きを実行し、ブレークポイントを外すと、残りの処理が進む。
    await stop.getByRole("button", { name: "続ける" }).click();
    await clearBreakpointInUi(page, request, "etcd", etcdTxnFn);
    await expectNothingStopped(page);
    expect(await submitted).toBe(200);
    const trace = await waitForTrace(request, name);
    await openFinishedTrace(page, trace.id);
    await expect(bindRows(page)).toHaveCount(1);
  } finally {
    await releaseBreakpoints(request, "etcd", etcdTxnFn);
    await waitRunning(request);
  }
  expect(errors).toEqual([]);
});

test("Deployment を送信している最中に、ブラウザからスナップショットを取る", async ({ page, request }) => {
  test.setTimeout(40 * 60_000);
  const errors = collectErrors(page);
  const name = newName("detail-snap");
  await page.goto("/snapshots");
  await expect(page.getByRole("heading", { name: "スナップショット", exact: true })).toBeVisible();
  await waitNoRecording(request);
  await submit(request, "create", deployment(name, 3));
  await page.getByRole("button", { name: "スナップショットを取る" }).click();

  // 止めた時間が出て、記録中のトレースにマークが付く（送信の最中に取れた）。
  const result = page.getByLabel("スナップショットの結果");
  await expect(result).toContainText("止めた時間", { timeout: 5 * 60_000 });
  await expect(result).toContainText("にスナップショットのマークを付けました");
  const snapshotId = /スナップショット (\S+) を取りました/.exec(await result.innerText())?.[1] ?? "";
  expect(snapshotId).not.toBe("");

  // すべてのコンポーネントのダンプが、1つのスナップショット（同じ瞬間）として並ぶ。
  const item = snapshotItem(page, snapshotId);
  await expect(item).toContainText("止めた時間");
  for (const c of components) {
    await expect(item.getByRole("link", { name: `${c} のダンプの goroutine を見る` })).toBeVisible();
  }

  // リースは切れず（起動し直しのマークがない）、送信の処理は最後まで進み、トレースも最後まで表示される。
  const trace = await waitForTrace(request, name);
  await openFinishedTrace(page, trace.id);
  await expect(page.getByRole("listitem", { name: `スナップショット ${snapshotId}` })).toBeVisible();
  await expect(restartMarks(page)).toHaveCount(0);
  await expect(bindRows(page)).toHaveCount(3);

  // 各コンポーネントの goroutine の一覧、スタック、引数とローカル変数を開ける。
  for (const c of components) {
    await openDump(page, snapshotId, c);
  }
  expect(errors).toEqual([]);
});

test("スナップショットを UI から消す", async ({ page, request }) => {
  const errors = collectErrors(page);
  const name = newName("detail-snap-del");
  const { snapshotId, traceId } = await snapshotWhileSubmitting(request, name);
  for (const c of components) {
    expect(boxHasSnapshot(c, snapshotId), `${c} のコンテナにダンプがありません`).toBe(true);
  }

  // 消すボタンは1度押すと確かめに変わり、もう1度押すと消す。
  await page.goto("/snapshots");
  const item = snapshotItem(page, snapshotId);
  await item.getByRole("button", { name: "消す", exact: true }).click();
  await expect(item.getByLabel("削除の確認")).toContainText("トレースは残ります");
  await item.getByRole("button", { name: "消してよい" }).click();
  await expect(item).toHaveCount(0);
  await expect(page.getByRole("alert", { name: "削除の失敗" })).toHaveCount(0);

  // 目録から除かれ、各コンテナのデータ置き場からも消える。
  expect(await snapshotIds(request)).not.toContain(snapshotId);
  for (const c of components) {
    expect(boxHasSnapshot(c, snapshotId), `${c} のコンテナにダンプが残っています`).toBe(false);
  }

  // トレースは残る（マークも残る）。
  await waitForTrace(request, name);
  await openFinishedTrace(page, traceId);
  await expect(page.getByRole("listitem", { name: `スナップショット ${snapshotId}` })).toBeVisible();
  expect(errors).toEqual([]);
});

test("追跡したまま、観測する箇所を1つ足して、Deployment を送信する", async ({ page, request }) => {
  const errors = collectErrors(page);
  const name = newName("detail-probe-add");
  const id = `scenario-added-${uniqueSuffix()}`;
  // 組み込みの定義にない、syncDeployment から呼ばれる関数の入口。送った Deployment を指す値を取り出す。
  const addedFn = "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).getReplicaSetsForDeployment";
  await waitNoRecording(request);
  // 先に記録を始め、記録の途中に足す（足した変更はその記録にすぐ反映される）。
  const { traceId = "" } = await call<{ traceId?: string }>(request, "TraceService", "StartRecording");
  // 足してから確かめるまで、kube-controller-manager の状態を1秒ごとに取り続ける（起動し直せば running 以外を通る）。
  const sampler = sampleStates(request);
  try {
    await page.goto(`/components/${kcm}/probes`);
    await expect(page.getByRole("heading", { name: "観測する箇所", exact: true })).toBeVisible();
    await addProbe(page, id, addedFn, [
      ["namespace", "d.ObjectMeta.Namespace"],
      ["name", "d.ObjectMeta.Name"],
    ]);
    await expect(page.getByRole("status")).toHaveText(`${id} を足しました。`);
    await expect(page.getByLabel("反映できなかった変更")).toHaveCount(0);
    await expect(page.getByRole("listitem", { name: id, exact: true })).toContainText("足したもの");

    // 記録の途中のまま送ると、足した箇所のステップがそのトレースに加わる。
    await submit(request, "create", deployment(name, 1));
    await page.goto(traceUrl(traceId));
    await expect(stepRows(page).filter({ hasText: addedFn }).first()).toBeVisible({ timeout: 5 * 60_000 });
    await tryCall(request, "TraceService", "StopRecording");
    await openFinishedTrace(page, traceId);
    // 足した箇所には関連付けのルールがないので、記録を止めて関連付けが決まると「ステップ」の一覧から外れ、
    // 最後の「関連付けられなかった処理」に入る（docs/requirements.md の「関連付けられなかった処理」）。
    const unmatched = page.getByRole("region", { name: "関連付けられなかった処理" });
    await expect(unmatched.getByRole("listitem").filter({ hasText: addedFn }).first()).toBeVisible();

    // プロセスを止めず、起動し直していない（起動し直しのマークがなく、状態がずっと running のまま）。
    await expect(restartMarks(page)).toHaveCount(0);
    expect([...statesOf(await sampler.stop(), kcm)], `${kcm} の状態`).toEqual(["running"]);

    // 元に戻す（足した定義は「外す」で消える）。
    await page.goto(`/components/${kcm}/probes`);
    await page.getByRole("button", { name: `${id} を外す` }).click();
    await expect(page.getByRole("status")).toHaveText(`${id} を外しました。`);
    await expect(page.getByRole("listitem", { name: id, exact: true })).toHaveCount(0);
  } finally {
    // 確かめで止めていれば2回目は何もしない。途中で投げたときも、状態を取り続けないように止める。
    await sampler.stop().catch(() => []);
    await tryCall(request, "TraceService", "StopRecording");
    await tryCall(request, "ProbeService", "RemoveProbe", { component: kcm, id });
  }
  expect(errors).toEqual([]);
});

test("観測する箇所を1つ外して、Deployment を送信する", async ({ page, request }) => {
  const errors = collectErrors(page);
  const name = newName("detail-probe-remove");
  // kube-scheduler の schedulingCycle を外すと、そこから assume への関連付け（Pod の UID）が切れる。assume は
  // 送った Deployment の Pod を指すので、消えずに「関連付けられなかった処理」に出る（0016 の決まり）。
  const removed = "scheduler-scheduling-cycle";
  try {
    await page.goto(`/components/${scheduler}/probes`);
    const item = page.getByRole("listitem", { name: removed, exact: true });
    await item.getByRole("button", { name: `${removed} を外す` }).click();
    await expect(page.getByRole("status")).toHaveText(`${removed} を外しました。`);
    await expect(item).toContainText("外している");

    const trace = await submitAndWait(request, name);
    await openFinishedTrace(page, trace.id);
    await expect(stepRows(page).filter({ hasText: "(*Scheduler).schedulingCycle" })).toHaveCount(0);
    const unmatched = page.getByRole("region", { name: "関連付けられなかった処理" });
    await expect(unmatched.getByRole("heading", { name: "関連付けられなかった処理" })).toBeVisible();
    await expect(unmatched.getByRole("listitem").filter({ hasText: "(*Scheduler).assume" }).first()).toBeVisible();

    // 元に戻す（組み込みの定義は「戻す」で戻る）。
    await page.goto(`/components/${scheduler}/probes`);
    await item.getByRole("button", { name: `${removed} を戻す` }).click();
    await expect(page.getByRole("status")).toHaveText(`${removed} を戻しました。`);
    await expect(item).not.toContainText("外している");
  } finally {
    await tryCall(request, "ProbeService", "RestoreProbe", { component: scheduler, id: removed });
  }
  expect(errors).toEqual([]);
});

// 追跡の負荷（#396）。送信の画面の「追跡のオーバーヘッドを測る」で、同じマニフェストを追跡しないで N 回、追跡して N 回送り、
// 結果のトレースに差の中央値と幅が出ることを確かめる。閾値はフェーズ1の計測結果で決めるので、ここでは値が出ることと、
// 測るために作ったオブジェクトが残らないことだけを見る。それぞれ送る回数は KAIDOKU_OVERHEAD_RUNS（デフォルト 15。#396 で
// 決めた組の数。6 回以上で差の中央値の95%信頼区間が出る）。1回ごとに作成と削除を追跡なしとありで4回待つので、回数に比例して長くなる。
const overheadRuns = Number(process.env.KAIDOKU_OVERHEAD_RUNS ?? 15);

test("追跡を有効にした状態と無効にした状態で、同じデータを送信する", async ({ page, request }) => {
  test.setTimeout(10 * 60_000 + overheadRuns * 4 * 60_000);
  const errors = collectErrors(page);
  const name = newName("detail-overhead");
  await waitNoRecording(request);

  await openKind(page, "apps/v1 Deployment");
  await replaceEditorLine(page, /^\s*name:\s*web$/, `name: ${name}`);
  await replaceEditorLine(page, /^\s*replicas:\s*\d+$/, "replicas: 1");
  await replaceEditorLine(page, /^\s*image:\s*\S+$/, "image: registry.k8s.io/pause:3.10");

  // 測定のフォームは、記録のしかたで「追跡のオーバーヘッドを測る」を選んだ送る手順に出る（#710）。
  await openSendStep(page, "追跡のオーバーヘッドを測る");
  const form = page.getByRole("form", { name: "追跡のオーバーヘッドを測る" });
  await form.getByLabel(/それぞれ送る回数/).fill(String(overheadRuns));
  await form.getByRole("button", { name: "測る" }).click();
  const state = form.getByLabel("オーバーヘッドの測定の状態");
  await expect(state).toContainText(`${name} を ${overheadRuns} 回ずつ送って測っています`);
  // 測っている途中は、測定も、1回ずつ送る記録のしかたに替えたときの送信も押せない。
  await expect(form.getByRole("button", { name: "測る" })).toBeDisabled();
  await openSendStep(page, "送って記録する");
  await expect(page.getByRole("form", { name: "送信" }).getByRole("button", { name: "送信" })).toBeDisabled();
  await openSendStep(page, "追跡のオーバーヘッドを測る");

  await expect(state).toContainText(`${name} を ${overheadRuns} 回ずつ送って測り終えました`, {
    timeout: overheadRuns * 4 * 60_000,
  });
  const measured = await call<{ traceId?: string }>(request, "TraceService", "GetOverheadMeasurement", {});
  expect(measured.traceId).toBeTruthy();
  const traceId = measured.traceId as string;

  // 結果のトレースに、差のまとめと、追跡したときとしないときの中央値が出る。
  await state.getByRole("link", { name: `結果のトレース ${traceId}` }).click();
  await expect(page).toHaveURL(new RegExp(`${traceUrl(traceId)}$`));
  const summary = page.getByRole("region", { name: "追跡のオーバーヘッド" });
  await expect(summary).toBeVisible();
  // 行の名前が部分一致で重ならないよう（「差の中央値」と「時間の差の中央値」など）、完全一致で探す。
  const exact = (text: string) => new RegExp(`^${text.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")}$`);
  const row = (label: string) =>
    summary
      .locator("dt")
      .filter({ hasText: exact(label) })
      .locator("xpath=following-sibling::dd[1]");
  await expect(row("送った回数")).toHaveText(`それぞれ ${overheadRuns} 回`);
  for (const label of [
    "時間の差の中央値",
    "差の四分位範囲（25%〜75%）",
    "追跡したときの時間の中央値",
    "追跡しないときの時間の中央値",
  ]) {
    await expect(row(label)).not.toContainText("不明");
  }
  if (overheadRuns >= 6) {
    await expect(row("差の中央値の95%信頼区間")).not.toContainText("出せません");
  }

  // API でも、組ごとの値がトレースに残っている。
  const res = await call<{
    trace: { overheadSummary?: Record<string, unknown>; result?: { overhead?: { runs?: unknown[] } } };
  }>(request, "TraceService", "GetTrace", { id: traceId });
  expect(res.trace.overheadSummary).toBeTruthy();
  expect(res.trace.result?.overhead?.runs ?? []).toHaveLength(overheadRuns);

  // 測るために作ったオブジェクト（untraced-N-名前、traced-N-名前）は残らない。
  const left = kubectl(["get", "deployments", "-n", "default", "-o", "name"])
    .split("\n")
    .map((l) => l.trim().replace(/^deployment\.apps\//, ""))
    .filter((n) => n.endsWith(`-${name}`) && /^(un)?traced-\d+-/.test(n));
  expect(left).toEqual([]);
  expect(errors).toEqual([]);
});
