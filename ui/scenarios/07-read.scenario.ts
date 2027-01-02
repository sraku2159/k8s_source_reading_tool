// 読む画面（docs/decisions/0023-goal-driven-reading.md）を、本物の kaidoku-dev で確かめる。Deployment を1つ送り、
// kube-controller-manager の syncDeployment のステップを読む画面で開いて、今のフレームのソースと変数、横のパネルの
// 「定義」タブ（定義は gopls が返す）、メニューの開閉、長い行の折り返し、画面の色の切り替えを見る。
// 行は参照先 v1.36.0 の kube-controller-manager のソースで選ぶ（06-source.scenario.ts と同じファイル）。
// 画面の操作の部品は、フェイクのバックエンドで回すテストと同じもの（e2e/tests/readScreen.ts）を使う。
import { expect, test, type APIRequestContext, type Page } from "@playwright/test";
import {
  backgroundLightness,
  chooseColorScheme,
  clickIdentifier,
  definitionSource,
  editorIn,
  editorLines,
  expectCurrentLineCentered,
  frameVariables,
  readCenter,
  shownLocation,
  sideTab,
} from "../e2e/tests/readScreen";
import { call } from "./support/api";
import { deleteDeployments, firstStepOf, stepUrl, submitAndWait } from "./support/detail";
import { cleanupKubeconfig } from "./support/kubectl";
import { collectErrors, testName } from "./support/page";
import { goplsTimeoutMs } from "./support/source";
import { lineAt } from "./support/lines";
import { rpc } from "./support/rpc";

const kcm = "kube-controller-manager";

/** Deployment の controller のファイル（v1.36.0）。 */
const controllerFile = "pkg/controller/deployment/deployment_controller.go";

/**
 * func (dc *DeploymentController) syncDeployment(ctx context.Context, key string) error { の行（v1.36.0 の 589 行目、
 * https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/deployment_controller.go#L589）。
 * syncDeployment の入口のステップでは、真ん中にこの行のあたりが出る。
 */
const syncDeploymentFuncLine = lineAt(589, 596);
// Monaco Editor は空白を改行しない空白（U+00A0）で描き、正規表現の toContainText は空白をそろえずに比べるので、
// 空白は \s で書く（\s は U+00A0 にも合う）。
const syncDeploymentSignature =
  /func\s\(dc\s\*DeploymentController\)\ssyncDeployment\(ctx\scontext\.Context,\skey\sstring\)\serror\s\{/;

/** type DeploymentController struct { の行（DeploymentController の定義）。空白は上と同じく \s で書く。 */
const typeDeclaration = /type\sDeploymentController\sstruct/;

/** このファイルで作った Deployment の名前。最後に kubectl で消す。 */
const created: string[] = [];

test.afterAll(() => {
  deleteDeployments(created);
  cleanupKubeconfig();
});

/** syncDeployment のステップ。このファイルのシナリオで同じものを使う。 */
let syncStepCache: { traceId: string; stepId: string; name: string } | undefined;

/** Deployment を1つ送り、そのトレースの syncDeployment（観測する箇所 kcm-deployment-sync）のステップを返す。 */
async function syncStep(request: APIRequestContext) {
  if (syncStepCache === undefined) {
    const name = testName("read");
    created.push(name);
    const trace = await submitAndWait(request, name);
    const step = await firstStepOf(request, trace.id, "kcm-deployment-sync");
    syncStepCache = { traceId: trace.id, stepId: step.id, name };
  }
  return syncStepCache;
}

/** 読む画面の URL。 */
const readUrl = (traceId: string, stepId: string) =>
  `/traces/${encodeURIComponent(traceId)}/read/${encodeURIComponent(stepId)}`;

/** 読む画面を開き、真ん中に syncDeployment のソースが出るまで待つ。開いた行の番号を返す。 */
async function openRead(page: Page, traceId: string, stepId: string): Promise<number> {
  await page.goto(readUrl(traceId, stepId));
  return shownCenterLine(page);
}

/** 真ん中のソースの見出しに出ている、deployment_controller.go の行の番号。 */
async function shownCenterLine(page: Page): Promise<number> {
  const center = readCenter(page);
  const heading = center.getByText(new RegExp(`^${controllerFile.replaceAll(".", "\\.")}:\\d+$`));
  await expect(heading).toBeVisible();
  await expect(editorLines(center)).toContainText(syncDeploymentSignature);
  const text = (await heading.textContent()) ?? "";
  const line = Number(/:(\d+)$/.exec(text)?.[1]);
  expect(line, `真ん中のソースの見出し: ${text}`).toBeGreaterThan(0);
  return line;
}

test("ステップのページから読む画面を開き、今のフレームのソースと変数を見る", async ({ page, request }) => {
  const errors = collectErrors(page);
  const { traceId, stepId, name } = await syncStep(request);
  await page.goto(stepUrl(traceId, stepId));
  await page
    .getByRole("region", { name: "ステップ", exact: true })
    .getByRole("link", { name: "読む画面で開く" })
    .click();
  await expect(page).toHaveURL(new RegExp(`/traces/${traceId}/read/${stepId}$`));

  // 真ん中に、いちばん上のフレーム（syncDeployment）のソースが、今の行を真ん中にして出る。
  const center = readCenter(page);
  await expect(center.getByLabel("ステップの概要")).toContainText(kcm);
  await shownCenterLine(page);
  await expectCurrentLineCentered(center);

  // 横のパネルの「変数」タブに、syncDeployment の引数とローカル変数が出る。key は送った Deployment のキー。
  await expect(sideTab(page, "変数")).toHaveAttribute("aria-selected", "true");
  const frame = frameVariables(page);
  const key = frame
    .getByRole("list", { name: "引数", exact: true })
    .getByRole("listitem", { name: "key", exact: true });
  await expect(key).toContainText(`default/${name}`, { timeout: 60_000 });

  // 開閉のボタンで開ける値があれば、1つ開いて中身が出ることを見る（何を記録するかは観測する箇所の定義による）。
  const toggles = frame.getByRole("button", { name: / を開く$/ });
  if ((await toggles.count()) > 0) {
    const toggle = toggles.first();
    const label = (await toggle.getAttribute("aria-label")) ?? "";
    const valueName = label.replace(/ を開く$/, "");
    await toggle.click();
    await expect(toggle).toHaveAttribute("aria-expanded", "true");
    await expect(frame.getByRole("list", { name: `${valueName} の中身`, exact: true }).first()).toBeVisible();
  } else {
    test.info().annotations.push({ type: "注意", description: "開閉のボタンで開ける引数とローカル変数がなかった。" });
  }

  // 読む画面からトレースのページのステップに戻れる。
  await center.getByRole("link", { name: "トレースの中で開く" }).click();
  await expect(page).toHaveURL(new RegExp(`/traces/${traceId}/steps/${stepId}$`));
  expect(errors).toEqual([]);
});

test("読む画面で Cmd か Ctrl を押しながら定義を開き、前へ、次へ、真ん中で開くを使う", async ({ page, request }) => {
  const errors = collectErrors(page);
  const { traceId, stepId } = await syncStep(request);
  const frameLine = await openRead(page, traceId, stepId);
  const center = readCenter(page);
  const side = definitionSource(page);

  // レシーバーの型 DeploymentController の定義を開く。横のパネルが「定義」タブに切り替わり、真ん中はそのまま。
  await clickIdentifier(center, syncDeploymentSignature, "DeploymentController", { definition: true });
  await expect(sideTab(page, "定義")).toHaveAttribute("aria-selected", "true");
  await expect(editorLines(side)).toContainText(typeDeclaration, { timeout: goplsTimeoutMs });
  await expect(shownLocation(center, controllerFile, frameLine)).toBeVisible();

  // 同じ行の syncDeployment の定義（この関数そのもの）を開く。タブの中の定義が2つになる。
  await clickIdentifier(center, syncDeploymentSignature, "syncDeployment", { definition: true });
  await expect(shownLocation(side, controllerFile, syncDeploymentFuncLine)).toBeVisible({ timeout: goplsTimeoutMs });
  await expect(editorIn(side)).toBeVisible();

  // 前へと次へで、開いた定義をたどる。
  const back = side.getByRole("button", { name: "定義の前へ" });
  const forward = side.getByRole("button", { name: "定義の次へ" });
  await back.click();
  await expect(editorLines(side)).toContainText(typeDeclaration);
  await expect(forward).toBeEnabled();
  await forward.click();
  await expect(shownLocation(side, controllerFile, syncDeploymentFuncLine)).toBeVisible();
  await expect(forward).toBeDisabled();

  // 真ん中で開くと、真ん中のソースがその定義に移り、前の位置に戻れる。
  await back.click();
  await expect(editorLines(side)).toContainText(typeDeclaration);
  await side.getByRole("button", { name: "真ん中で開く" }).click();
  await expect(editorLines(center)).toContainText(typeDeclaration);
  await expectCurrentLineCentered(center);
  await center.getByRole("button", { name: "前の位置に戻る" }).click();
  await expect(shownLocation(center, controllerFile, frameLine)).toBeVisible();
  expect(errors).toEqual([]);
});

test("読む画面でメニューを畳み、長い行の折り返しと画面の色を切り替える", async ({ page, request }) => {
  const errors = collectErrors(page);
  const { traceId, stepId } = await syncStep(request);
  await openRead(page, traceId, stepId);
  const nav = page.getByRole("navigation", { name: "ページ", exact: true });

  // メニューを畳むと、開き直しても畳んだまま。
  await page.getByRole("button", { name: "メニューを畳む" }).click();
  await expect(page.getByRole("button", { name: "メニューを広げる" })).toHaveAttribute("aria-expanded", "false");
  await expect(nav).toHaveAttribute("data-rail", "true");

  // 長い行を折り返すようにする（v1.36.0 のこのあたりに画面の幅より長い行があるとは限らないので、切り替えと
  // 覚えることだけを見る。折り返した見た目はフェイクのバックエンドのテストで見る）。
  const wrap = () => readCenter(page).getByRole("switch", { name: "長い行を折り返す" });
  await expect(wrap()).not.toBeChecked();
  await wrap().click();
  await expect(wrap()).toBeChecked();

  // 明るい色にすると、エディタも明るい色になる。
  await chooseColorScheme(page, "明るい");
  await expect.poll(() => backgroundLightness(editorIn(readCenter(page)))).toBeGreaterThan(0.5);

  // 開き直しても、3つとも同じ。
  await openRead(page, traceId, stepId);
  await expect(page.getByRole("button", { name: "メニューを広げる" })).toBeVisible();
  await expect(nav).toHaveAttribute("data-rail", "true");
  await expect(wrap()).toBeChecked();
  await expect(page.locator("html")).toHaveAttribute("data-mantine-color-scheme", "light");

  // 元に戻す（このテストのブラウザの中だけの設定だが、ほかの操作と同じく戻しておく）。
  await page.getByRole("button", { name: "メニューを広げる" }).click();
  await expect(nav).not.toHaveAttribute("data-rail");
  await wrap().click();
  await expect(wrap()).not.toBeChecked();
  await chooseColorScheme(page, "暗い");
  await expect.poll(() => backgroundLightness(editorIn(readCenter(page)))).toBeLessThan(0.5);
  expect(errors).toEqual([]);
});

/** 読む画面の横のパネルのタブ（readScreen.ts の sideTab にない名前も使う）。 */
const panelTab = (page: Page, name: string) =>
  page.getByRole("tablist", { name: "横のパネル" }).getByRole("tab", { name, exact: true });

/** 今のステップの ID（URL の /read/<id>）。 */
const openedStep = (page: Page) => decodeURIComponent(/\/read\/([^/?#]+)/.exec(page.url())?.[1] ?? "");

/** ステップの ID の番号（s12 なら 12）。画面では「ステップ 12」と出す。 */
const numberOf = (stepId: string) => stepId.replace(/^s/, "");

test("[169][178] ボタンと K と J で前と次のステップに移ると、前後のステップのタブの相手と合う", async ({
  page,
  request,
}) => {
  const errors = collectErrors(page);
  const { traceId, stepId } = await syncStep(request);
  await page.goto(`${readUrl(traceId, stepId)}?panel=steps`);
  await expect(panelTab(page, "前後のステップ")).toHaveAttribute("aria-selected", "true");
  const flow = page.getByRole("region", { name: "処理の流れの順" });
  const other = (side: "前" | "次") => flow.getByRole("listitem", { name: `処理の流れの順で${side}のステップ` });
  const moves = page.getByRole("group", { name: "ステップの移動" });
  /** side の相手のステップの番号。 */
  const otherNumber = async (side: "前" | "次") => {
    const link = other(side).getByRole("link");
    await expect(link).toHaveText(/^ステップ \d+$/);
    return ((await link.textContent()) ?? "").replace("ステップ ", "");
  };

  // 次のステップに移ると、開いているのはタブに出ていた相手で、そこの「前」は元のステップになる。タブは開いたまま。
  const next = await otherNumber("次");
  await moves.getByRole("button", { name: "次のステップ" }).click();
  await expect.poll(() => numberOf(openedStep(page))).toBe(next);
  await expect(panelTab(page, "前後のステップ")).toHaveAttribute("aria-selected", "true");
  await expect.poll(() => otherNumber("前")).toBe(numberOf(stepId));
  await moves.getByRole("button", { name: "前のステップ" }).click();
  await expect.poll(() => openedStep(page)).toBe(stepId);

  // K と J も同じ。
  await expect.poll(() => otherNumber("次")).toBe(next);
  await page.keyboard.press("j");
  await expect.poll(() => numberOf(openedStep(page))).toBe(next);
  await expect.poll(() => otherNumber("前")).toBe(numberOf(stepId));
  await page.keyboard.press("k");
  await expect.poll(() => openedStep(page)).toBe(stepId);

  // 並びの番号（N / 全体 件目）は、次に移ると進む（あいだに関係しないステップがあると、1つより多く進む）。
  const position = async () =>
    Number(/^(\d+) \//.exec((await readCenter(page).getByLabel("ステップの概要").textContent()) ?? "")?.[1]);
  const at = await position();
  await page.keyboard.press("j");
  await expect.poll(position).toBeGreaterThan(at);
  expect(errors).toEqual([]);
});

test("[169] 最初のステップでは前に、最後のステップでは次に移れない", async ({ page, request }) => {
  const errors = collectErrors(page);
  const { traceId } = await syncStep(request);
  // GetTrace は、関係するステップだけを処理の流れの順に返す（読む画面が並べるものと同じ）。
  const { trace } = await call<{ trace?: { steps?: { id: string }[] } }>(
    request,
    rpc("TraceService", "GetTrace", {
      id: traceId,
    }),
  );
  const ids = (trace?.steps ?? []).map((s) => s.id);
  expect(ids.length).toBeGreaterThan(1);
  const moves = page.getByRole("group", { name: "ステップの移動" });
  for (const [id, side, key] of [
    [ids[0], "前", "k"],
    [ids[ids.length - 1], "次", "j"],
  ] as const) {
    await page.goto(`${readUrl(traceId, id ?? "")}?panel=steps`);
    await expect(page.getByText(`${side}のステップはありません。`)).toBeVisible();
    await expect(moves.getByRole("button", { name: `${side}のステップ` })).toBeDisabled();
    await page.keyboard.press(key);
    await expect.poll(() => openedStep(page)).toBe(id);
  }
  expect(errors).toEqual([]);
});

test("[170][171] ボタンと H と L でスタックを外と中にたどると、ソースと変数がそのフレームのものになる", async ({
  page,
  request,
}) => {
  const errors = collectErrors(page);
  const { traceId, stepId } = await syncStep(request);
  await openRead(page, traceId, stepId);
  const stack = page.getByRole("group", { name: "スタック" });
  const opened = stack.getByLabel("開いているフレーム");
  const list = page.getByRole("list", { name: "記録したスタック" });
  const current = list.locator("li[aria-current=true]");
  /**
   * N 番目（1から）のフレームを開いていること。真ん中の見出しと、変数のタブの選んでいる行が、同じ関数になる。コードを表示して
   * いることは、ソースのある関数にだけ出る。
   */
  const expectFrame = async (n: number, { source }: { source: boolean } = { source: true }) => {
    await expect(opened).toContainText(new RegExp(`^フレーム ${n} / \\d+`));
    const name = (await opened.locator("code").textContent()) ?? "";
    await expect(current).toHaveCount(1);
    await expect(current.locator("code").first()).toHaveText(name);
    await expect(current.getByText("この関数のコードを表示しています。")).toHaveCount(source ? 1 : 0);
  };
  await expectFrame(1);
  await expect(stack.getByRole("button", { name: "中へ入る" })).toBeDisabled();
  await stack.getByRole("button", { name: "外へ出る" }).click();
  await expect(page).toHaveURL(/frame=1/);
  // syncDeployment は syncHandler に値として渡してあるので、すぐ外側は、コンパイラが作った関数（syncDeployment-fm）になる。
  // これにはソースがないので、ソースの代わりに理由を出すのが正しい。
  await expectFrame(2, { source: false });
  await expect(readCenter(page)).toContainText("この関数はコンパイラが作ったものなので、ソースコードはありません。");
  // その外側は、syncHandler を呼び出している行。
  await page.keyboard.press("h");
  await expectFrame(3);
  await expect(editorLines(readCenter(page))).toContainText("dc.syncHandler(ctx, key)");
  await page.keyboard.press("l");
  await expectFrame(2, { source: false });
  await stack.getByRole("button", { name: "中へ入る" }).click();
  await expectFrame(1);
  await expect(editorLines(readCenter(page))).toContainText(syncDeploymentSignature);
  expect(errors).toEqual([]);
});

test("[176] 定義をたどったあと「この関数のコードを表示する」で、選んでいる関数のコードに戻る", async ({
  page,
  request,
}) => {
  const errors = collectErrors(page);
  const { traceId, stepId } = await syncStep(request);
  const frameLine = await openRead(page, traceId, stepId);
  const center = readCenter(page);
  await clickIdentifier(center, syncDeploymentSignature, "DeploymentController", { definition: true });
  const side = definitionSource(page);
  await expect(editorLines(side)).toContainText(typeDeclaration, { timeout: goplsTimeoutMs });
  await side.getByRole("button", { name: "真ん中で開く" }).click();
  await expect(editorLines(center)).toContainText(typeDeclaration);

  await panelTab(page, "変数").click();
  await expect(page.getByText("この関数のコードを表示しています。")).toHaveCount(0);
  await page.getByRole("button", { name: "この関数のコードを表示する" }).click();
  await expect(shownLocation(center, controllerFile, frameLine)).toBeVisible();
  await expect(page.getByText("この関数のコードを表示しています。")).toBeVisible();
  expect(errors).toEqual([]);
});

test("[179][182] 観測する箇所とスナップショットのタブに、API と同じ一覧が出る", async ({ page, request }) => {
  const errors = collectErrors(page);
  const { traceId, stepId } = await syncStep(request);
  await openRead(page, traceId, stepId);
  await panelTab(page, "観測する箇所").click();
  await expect(page).toHaveURL(/panel=probes/);
  const { probes = [] } = await call<{ probes?: { definition?: { id?: string } }[] }>(
    request,
    rpc("ProbeService", "ListProbes", { component: kcm }),
  );
  expect(probes.length).toBeGreaterThan(0);
  for (const p of probes) {
    await expect(page.getByRole("listitem", { name: p.definition?.id ?? "", exact: true })).toBeAttached();
  }

  await panelTab(page, "スナップショット").click();
  await expect(page).toHaveURL(/panel=snapshots/);
  const { snapshots = [] } = await call<{ snapshots?: { id: string }[] }>(
    request,
    rpc("SnapshotService", "ListSnapshots"),
  );
  const items = page.getByRole("list", { name: "スナップショット", exact: true }).getByRole("listitem", {
    name: /^スナップショット /,
  });
  if (snapshots.length === 0) {
    await expect(page.getByText(/^スナップショットはまだありません。/)).toBeVisible();
  }
  await expect(items).toHaveCount(snapshots.length);
  // 真ん中のソースは、タブを替えても出たまま。
  await expect(editorLines(readCenter(page))).toContainText(syncDeploymentSignature);
  expect(errors).toEqual([]);
});

test("[7] 操作の一覧から、次のステップ、スタックの外、横のパネルのタブを開く", async ({ page, request }) => {
  const errors = collectErrors(page);
  const { traceId, stepId } = await syncStep(request);
  await openRead(page, traceId, stepId);
  const run = async (query: string, label: string) => {
    await page.keyboard.press("ControlOrMeta+K");
    const dialog = page.getByRole("dialog", { name: "操作の一覧" });
    await dialog.getByRole("combobox", { name: "操作を探す" }).fill(query);
    await dialog
      .getByRole("group", { name: "このページ" })
      .getByRole("option", { name: new RegExp(label) })
      .click();
    await expect(dialog).toBeHidden();
  };
  await run("外へ", "外へ出る");
  await expect(page.getByLabel("開いているフレーム")).toContainText(/^フレーム 2 \//);
  await run("観測する箇所", "観測する箇所");
  await expect(panelTab(page, "観測する箇所")).toHaveAttribute("aria-selected", "true");
  await run("次の", "次のステップに移る");
  await expect.poll(() => openedStep(page)).not.toBe(stepId);
  expect(errors).toEqual([]);
});
