// 受入条件の「ソースコードの閲覧と周辺情報の受入条件」の各行と、「データの追跡とソースコードリーディングの受入条件」の
// 「スタックトレースのフレームを選ぶ」の行を、本物の kaidoku-dev で確かめる（docs/requirements.md）。
// 行は参照先 v1.36.0 の kube-controller-manager のソースで選ぶ。定義、実装、呼び出し元は gopls が、行を変更した PR と KEP は
// git の履歴と GitHub が返すので、実在して PR の履歴がある行を使う。
import { expect, test, type APIRequestContext, type Locator, type Page } from "@playwright/test";
import { call, cleanUp, submit, waitForTrace } from "./support/api";
import { deployment } from "./support/manifests";
import { collectErrors, testName } from "./support/page";
import {
  codeUrl,
  currentLine,
  findFromSelection,
  goBack,
  goplsTimeoutMs,
  lineDetails,
  lineInfoTimeoutMs,
  locationOf,
  navigationItem,
  navigationList,
  parsePermalink,
  rawFileUrl,
  selectIdentifier,
  shownCommit,
  sourceLine,
  sourcePane,
} from "./support/source";
import { lineAt } from "./support/lines";
import { rpc } from "./support/rpc";

const component = "kube-controller-manager";

/** その行を変更した PR に書かれた KEP を、調べていないか（GitHub のトークンがないとき）。 */
async function lineKepsSkipped(request: APIRequestContext, path: string, line: number): Promise<boolean> {
  const res = await call<{ kepsSkipped?: boolean }>(
    request,
    rpc("SourceService", "GetLineInfo", { component, path, line: BigInt(line) }),
  );
  return res.kepsSkipped ?? false;
}

/**
 * Deployment の controller のファイル（v1.36.0）。行は
 * https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/deployment_controller.go で確かめた。
 */
const controllerFile = "pkg/controller/deployment/deployment_controller.go";
const controllerLines = {
  /** dLister appslisters.DeploymentLister（DeploymentController の項目。型は interface）。 */
  dListerField: lineAt(81, 85),
  /** dc.syncHandler = dc.syncDeployment（syncDeployment を値として渡している、gopls が呼び出し元として返す箇所）。 */
  syncHandlerAssign: lineAt(152, 164),
  /** func (dc *DeploymentController) getReplicaSetsForDeployment(...)。 */
  getReplicaSetsFunc: lineAt(539, 546),
  /** func (dc *DeploymentController) syncDeployment(ctx context.Context, key string) error {。 */
  syncDeploymentFunc: lineAt(589, 596),
  /** deployment, err := dc.dLister.Deployments(namespace).Get(name)（Deployments は interface のメソッド）。 */
  listerCall: lineAt(603, 610),
  /** rsList, err := dc.getReplicaSetsForDeployment(ctx, d)。 */
  getReplicaSetsCall: lineAt(628, 634),
} as const;

/** client-go の Deployment の lister（staging か vendor の下）の位置。DeploymentLister の実装がここにある。 */
const deploymentListerFile = /client-go\/listers\/apps\/v1\/deployment\.go:\d+$/;

/**
 * Deployment の sync のファイル（v1.36.0）。514 行目は feature gate DeploymentReplicaSetTerminatingReplicas を判定し、
 * 515 行目はその KEP（3973）の PR で足した行
 * （https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/sync.go?plain=1#L514）。
 */
const syncFile = "pkg/controller/deployment/sync.go";
const gateLine = lineAt(514, 526);
const terminatingReplicasLine = lineAt(515, 527);
/** 「ソースコードの行を選ぶ」で、はじめに開く行（選ぶ行とは別の行にして、選ぶと周辺情報が変わることを確かめる）。 */
const syncOpenLine = lineAt(505, 517);

/**
 * 514 行目の feature gate の、v1.36.0 での定義。1.35 からベータでデフォルトは有効、KEP は 3973
 * （https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/features/kube_features.go?plain=1#L1419 と #L304）。
 */
const gate = { name: "DeploymentReplicaSetTerminatingReplicas", description: "デフォルトは有効（ベータ）", kep: 3973 };

/** syncDeployment のフレームの短い名前（StepPage のフレームの表示と、ソースのボタンの名前）。 */
const syncDeploymentFrame = "deployment.(*DeploymentController).syncDeployment";

/** 開いた位置の n 行目にある識別子 name から、定義へジャンプし、開いた行が expected を含むことを確かめる。 */
async function jumpToDefinition(pane: Locator, from: { line: number; name: string }, to: number, expected: string) {
  await selectIdentifier(pane, from.line, from.name);
  await findFromSelection(pane, "定義へ");
  await expect(locationOf(pane, controllerFile, to)).toBeVisible({ timeout: goplsTimeoutMs });
  await expect(currentLine(pane)).toContainText(expected);
}

/** n 行目の識別子 name の実装の一覧を出し、client-go の lister の実装を開いて、開いた行が expected を含むことを確かめる。 */
async function openImplementation(pane: Locator, from: { line: number; name: string }, expected: string) {
  await selectIdentifier(pane, from.line, from.name);
  await findFromSelection(pane, "実装の一覧");
  const list = navigationList(pane, `${from.name} の実装`);
  const item = navigationItem(list, deploymentListerFile);
  await expect(item).toBeVisible({ timeout: goplsTimeoutMs });
  await item.click();
  await expect(currentLine(pane)).toContainText(expected);
}

/** ソースコードのページで、ディレクトリの一覧をたどって file を開く。 */
async function openFromListing(page: Page, file: string) {
  const parts = file.split("/");
  for (const [i, name] of parts.entries()) {
    const dir = parts.slice(0, i).join("/");
    const listing = page.getByRole("list", { name: `${dir === "" ? "リポジトリの直下" : dir} の中身`, exact: true });
    const isFile = i === parts.length - 1;
    await listing.getByRole("link", { name: isFile ? name : `${name}/`, exact: true }).click();
  }
}

/** トレースのページで、kube-controller-manager の syncDeployment のステップを開く。 */
async function openSyncDeploymentStep(page: Page, traceId: string) {
  await page.goto(`/traces/${encodeURIComponent(traceId)}`);
  const row = page
    .getByRole("list", { name: "ステップ", exact: true })
    .getByRole("listitem")
    .filter({ hasText: "syncDeployment" })
    .first();
  await row.getByRole("link", { name: component, exact: true }).click();
  await expect(page.getByRole("region", { name: "ステップ", exact: true })).toBeVisible();
}

/** 作った Deployment を消す。消す送信で新しい記録を始めない（ほかの行の送信のトレースを妨げない）。 */
async function removeDeployment(request: APIRequestContext, name: string) {
  await cleanUp(
    request,
    rpc("ObjectService", "SubmitObject", {
      operation: "delete",
      manifest: deployment(name),
      withoutRecording: true,
    }),
  );
}

test.describe("ソースコードの閲覧と周辺情報", () => {
  test("コンポーネントのソースコードを一覧から開く", async ({ page }) => {
    const errors = collectErrors(page);
    await page.goto(`/components/${component}`);
    await page
      .getByRole("navigation", { name: "コンポーネントのページ" })
      .getByRole("link", { name: "ソースコード" })
      .click();
    await openFromListing(page, controllerFile);
    const pane = sourcePane(page);
    await expect(locationOf(pane, controllerFile, 1)).toBeVisible();
    await expect(pane).toContainText("package deployment");

    // syncDeployment のあたりを開く（開く行はページの検索部分 line に持つ）。
    await page.goto(codeUrl(component, controllerFile, controllerLines.listerCall));
    await expect(sourceLine(pane, controllerLines.listerCall)).toHaveAttribute("aria-current", "true");

    // 定義へのジャンプ: 同じファイルの関数の定義を開き、前の位置に戻る。
    await jumpToDefinition(
      pane,
      { line: controllerLines.getReplicaSetsCall, name: "getReplicaSetsForDeployment" },
      controllerLines.getReplicaSetsFunc,
      "func (dc *DeploymentController) getReplicaSetsForDeployment(",
    );
    await goBack(pane);
    await expect(locationOf(pane, controllerFile, controllerLines.listerCall)).toBeVisible();

    // 実装への移動: interface（DeploymentLister）のメソッド Deployments から、client-go の lister の実装を開く。
    await openImplementation(
      pane,
      { line: controllerLines.listerCall, name: "Deployments" },
      "func (s *deploymentLister) Deployments(",
    );
    await goBack(pane);
    await expect(locationOf(pane, controllerFile, controllerLines.listerCall)).toBeVisible();

    // 呼び出し元の一覧: syncDeployment は syncHandler に値として渡して呼ぶ。
    await selectIdentifier(pane, controllerLines.syncDeploymentFunc, "syncDeployment");
    await findFromSelection(pane, "呼び出し元");
    const callers = navigationList(pane, "syncDeployment の呼び出し元");
    const caller = navigationItem(callers, `${controllerFile}:${controllerLines.syncHandlerAssign}`);
    await expect(caller).toBeVisible({ timeout: goplsTimeoutMs });
    await caller.click();
    await expect(currentLine(pane)).toContainText("dc.syncHandler = dc.syncDeployment");

    expect(errors).toEqual([]);
  });

  test("ソースコードの行を選ぶ", async ({ page, request }) => {
    const errors = collectErrors(page);
    await page.goto(codeUrl(component, syncFile, syncOpenLine));
    const pane = sourcePane(page);
    await expect(lineDetails(page, syncOpenLine)).toBeVisible();

    // KEP 3973 の PR で足した行の識別子を選ぶと、周辺情報がその行のものに変わる。
    await selectIdentifier(pane, terminatingReplicasLine, "TerminatingReplicas");
    const details = lineDetails(page, terminatingReplicasLine);
    await expect(details).toBeVisible();
    const prs = details.getByRole("list", { name: "この行を変更した PR" });
    await expect(prs).toBeVisible({ timeout: lineInfoTimeoutMs });
    const pr = prs.getByRole("link", { name: /^#\d+/ }).first();
    await expect(pr).toHaveAttribute("href", /^https:\/\/github\.com\/kubernetes\/kubernetes\/pull\/\d+$/);
    await expect(details.getByRole("alert")).toHaveCount(0);
    // PR の本文に書かれた KEP。この行は KEP 3973 の機能の行なので、履歴の PR のどれかが KEP を書いているはず。本文は GitHub の
    // トークンがないと読めないので、ないときは、調べていないことと、その理由が出る。
    const skipped = details.getByText(
      "PR に書かれた KEP は調べていません。PR の本文を GitHub から読むには、GitHub のトークンが要ります。",
    );
    const kep = prs.getByRole("link", { name: /^KEP-\d+/ }).first();
    if (await lineKepsSkipped(request, syncFile, terminatingReplicasLine)) {
      await expect(skipped).toBeVisible();
      await expect(kep).toHaveCount(0);
    } else {
      await expect(skipped).toHaveCount(0);
      await expect(kep).toHaveAttribute("href", /kubernetes\/enhancements|kep\.k8s\.io/);
    }

    expect(errors).toEqual([]);
  });

  test("feature gate を判定している行を開く", async ({ page }) => {
    const errors = collectErrors(page);
    await page.goto(codeUrl(component, syncFile, gateLine));
    const pane = sourcePane(page);
    await expect(currentLine(pane)).toContainText(`utilfeature.DefaultFeatureGate.Enabled(features.${gate.name})`);

    const gates = lineDetails(page, gateLine).getByRole("list", { name: "この行で判定している feature gate" });
    const item = gates.getByRole("listitem").filter({ hasText: gate.name });
    await expect(item).toContainText(`${gate.name}: ${gate.description}`);
    const kep = item.getByRole("link", { name: new RegExp(`^KEP-${gate.kep}\\b`) });
    await expect(kep).toHaveAttribute("href", new RegExp(`${gate.kep}`));

    expect(errors).toEqual([]);
  });
});

test.describe("データの追跡とソースコードリーディング", () => {
  test("スタックトレースのフレームを選ぶ", async ({ page, context, request, baseURL }) => {
    const errors = collectErrors(page);
    await context.grantPermissions(["clipboard-read", "clipboard-write"], { origin: baseURL });
    const name = testName("source-frame");
    await submit(request, "create", deployment(name));
    try {
      const trace = await waitForTrace(request, name);
      await openSyncDeploymentStep(page, trace.id);

      // フレームを選ぶと、そのフレームのファイルと行のソースコードが出る。
      const flow = page.getByRole("region", { name: "関数の流れ", exact: true });
      const sourceButton = (root: Page | Locator) =>
        root.getByRole("button", { name: `${syncDeploymentFrame} のソースコード`, exact: true });
      await sourceButton(flow).click();
      const pane = sourcePane(flow);
      await expect(currentLine(pane)).toBeVisible();
      const frameLine = await shownLine(pane);
      await expect(pane.getByText(`${controllerFile}:${frameLine}`, { exact: true })).toBeVisible();
      // has の locator は絞り込む要素（listitem）の中から探すので、関数の流れから始めずにページから作る。
      await expect(flow.getByRole("listitem").filter({ has: sourceButton(page) })).toContainText(
        `deployment_controller.go:${frameLine}`,
      );
      await expect(pane).toContainText(
        "func (dc *DeploymentController) syncDeployment(ctx context.Context, key string) error {",
      );

      // 定義へジャンプし（dLister の項目）、その型の interface から実装の一覧へ移る。
      await jumpToDefinition(
        pane,
        { line: controllerLines.listerCall, name: "dLister" },
        controllerLines.dListerField,
        "dLister appslisters.DeploymentLister",
      );
      await openImplementation(
        pane,
        { line: controllerLines.dListerField, name: "DeploymentLister" },
        "type deploymentLister struct",
      );
      await goBack(pane);
      await goBack(pane);
      await expect(pane.getByText(`${controllerFile}:${frameLine}`, { exact: true })).toBeVisible();

      await checkPermalink(page, pane, frameLine, request);
    } finally {
      await removeDeployment(request, name);
    }
    expect(errors).toEqual([]);
  });
});

/** 枠で開いた行（強調している行）の番号。 */
async function shownLine(pane: Locator): Promise<number> {
  const label = (await currentLine(pane).getAttribute("aria-label")) ?? "";
  const n = Number(/^(\d+) 行目$/.exec(label)?.[1]);
  expect(n, `開いた行の表示: ${label}`).toBeGreaterThan(0);
  return n;
}

/**
 * permalink をコピーし、クリップボードの値が、参照先のコミットの controllerFile の line 行目を指すことを確かめる。
 * 参照先の作業ツリーに変更がなければ、その行の中身がリモートの同じコミットの同じ行と一致することも確かめる。
 */
async function checkPermalink(page: Page, pane: Locator, line: number, request: APIRequestContext) {
  await pane.getByRole("button", { name: "permalink をコピー", exact: true }).click();
  await expect(pane.getByRole("status")).toContainText("permalink をコピーしました。");
  const copied = await page.evaluate(() => navigator.clipboard.readText());
  await expect(pane.getByRole("link", { name: "permalink", exact: true })).toHaveAttribute("href", copied);

  const permalink = parsePermalink(copied);
  expect(permalink, `permalink の形: ${copied}`).toBeDefined();
  if (!permalink) {
    return;
  }
  expect(permalink.path).toBe(controllerFile);
  expect(permalink.line).toBe(line);
  expect(permalink.commit).toBe(await shownCommit(pane));

  if ((await pane.getByRole("note").count()) > 0) {
    test.info().annotations.push({
      type: "注意",
      description: "参照先の作業ツリーに変更があるので、行の中身をリモートと比べなかった。",
    });
    return;
  }
  const res = await request.get(rawFileUrl(permalink));
  expect(res.ok(), `${rawFileUrl(permalink)}: ${res.status()}`).toBe(true);
  const remote = (await res.text()).split(/\r?\n/)[line - 1] ?? "";
  expect(((await currentLine(pane).textContent()) ?? "").trim()).toBe(remote.trim());
}
