// 読む画面（docs/decisions/0023-goal-driven-reading.md）を、本物の kaidoku-dev で確かめる。Deployment を1つ送り、
// kube-controller-manager の syncDeployment のステップを読む画面で開いて、今のフレームのソースと変数、横のパネルの
// 「定義」タブ（定義は gopls が返す）、メニューの開閉、長い行の折り返し、画面の色の切り替えを見る。
// 行は参照先 v1.36.0 の kube-controller-manager のソースで選ぶ（06-source.scenario.ts と同じファイル）。
// 画面の操作の部品は、偽のバックエンドで回すテストと同じもの（e2e/tests/readScreen.ts）を使う。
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
import { deleteDeployments, firstStepOf, stepUrl, submitAndWait } from "./support/detail";
import { cleanupKubeconfig } from "./support/kubectl";
import { collectErrors, uniqueSuffix } from "./support/page";
import { goplsTimeoutMs } from "./support/source";

const kcm = "kube-controller-manager";

/** Deployment の controller のファイル（v1.36.0）。 */
const controllerFile = "pkg/controller/deployment/deployment_controller.go";

/**
 * func (dc *DeploymentController) syncDeployment(ctx context.Context, key string) error { の行（v1.36.0 の 589 行目、
 * https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/deployment_controller.go#L589）。
 * syncDeployment の入口のステップでは、真ん中にこの行のあたりが出る。
 */
const syncDeploymentFuncLine = 589;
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
    const name = `read-${uniqueSuffix()}`;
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

  // 受け手の型 DeploymentController の定義を開く。横のパネルが「定義」タブに切り替わり、真ん中はそのまま。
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
  const nav = page.getByRole("navigation", { name: "ページ" });

  // メニューを畳むと、開き直しても畳んだまま。
  await page.getByRole("button", { name: "メニューを畳む" }).click();
  await expect(page.getByRole("button", { name: "メニューを広げる" })).toHaveAttribute("aria-expanded", "false");
  await expect(nav).toHaveAttribute("data-rail", "true");

  // 長い行を折り返すようにする（v1.36.0 のこのあたりに画面の幅より長い行があるとは限らないので、切り替えと
  // 覚えることだけを見る。折り返した見た目は偽のバックエンドのテストで見る）。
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
