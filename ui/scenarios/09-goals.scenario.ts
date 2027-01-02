// ゴールの一覧とゴールのページ（docs/decisions/0023-goal-driven-reading.md、0031-goal-store.md）を、本物の kaidoku-dev で確かめる。
// 名前の頭の [番号] は、画面と操作の一覧の番号。どのテストも、自分で作ったゴールだけを使い、終わったら消す。
// 「このゴールで読む」を押すとブレークポイントと観測する箇所が替わるので、始める前に読んでいたゴールに最後に戻す（support/goals.ts）。
import { expect, test, type APIRequestContext, type Page } from "@playwright/test";
import { readCenter } from "../e2e/tests/readScreen";
import { call, cleanUp, cleanUpStep } from "./support/api";
import {
  breakpointIds,
  collectSnapshots,
  deleteDeployments,
  deleteSnapshots,
  releaseBreakpoints,
  snapshotIds,
} from "./support/detail";
import { componentSelect, locationInput } from "./support/detailPage";
import {
  currentGoalId,
  getGoal,
  goalForm,
  GoalBox,
  goalIdFromUrl,
  openGoalPage,
  readButton,
  readGoal,
  readingBar,
  saveGoal,
  submitForGoal,
  unsavedProbeChanges,
} from "./support/goals";
import { cleanupKubeconfig, kubectl } from "./support/kubectl";
import { deployment } from "./support/manifests";
import { collectErrors, testName } from "./support/page";
import { chooseOperation, editorLines, formField, kindSelect, pressSubmit } from "./support/submit";
import { getTrace, recording, waitFinished, waitForTraceOf, waitIdle } from "./support/trace";
import { rpc } from "./support/rpc";

const kcm = "kube-controller-manager";

/**
 * 置いても止まらない関数。Deployment の controller が、古い API の rollbackTo を頼まれたときだけ呼ぶ
 * （https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/rollback.go#L33）。
 */
const quietFn = "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).rollback";

const goals = new GoalBox();

/** このファイルで作った Deployment。最後に kubectl で消す。 */
const created: string[] = [];

function newDeployment(what: string): string {
  const name = testName(what);
  created.push(name);
  return name;
}

test.beforeEach(async ({ request }) => {
  await goals.start(request);
});

test.afterEach(async ({ request }) => {
  await releaseBreakpoints(request, kcm, quietFn);
  await cleanUpStep(() => waitIdle(request));
  await goals.finish(request);
});

test.afterAll(() => {
  deleteDeployments(created);
  cleanupKubeconfig();
});

const subgoalList = (page: Page) => page.getByRole("list", { name: "サブゴール", exact: true });
const subgoalField = (page: Page, n: number) => page.getByRole("textbox", { name: `サブゴール ${n}`, exact: true });
const subgoalDone = (page: Page, n: number) => page.getByRole("checkbox", { name: `サブゴール ${n} を済みにする` });
const goalInList = (page: Page, title: string) =>
  page.getByRole("list", { name: "ゴール", exact: true }).getByRole("listitem", { name: title, exact: true });

test("[190][191] ゴールを立て、文と YAML とメモを直して保存する", async ({ page, request }) => {
  const errors = collectErrors(page);
  const title = testName("goal");
  const reading = await currentGoalId(request);
  await page.goto("/goals");
  await page.getByRole("textbox", { name: "知りたいこと" }).fill(title);
  await page.getByRole("button", { name: "ゴールを立てる" }).click();
  const id = goals.own(await goalIdFromUrl(page));
  await expect(page.getByRole("heading", { level: 1, name: title })).toBeVisible();
  expect(await currentGoalId(request), "立てて開いただけでは、読んでいるゴールは替わらない").toBe(reading);

  const edited = `${title} 直したもの`;
  const yaml = deployment(testName("yaml"), 2);
  const note = "# メモ\n\n- `記号` と 日本語\n";
  const form = goalForm(page);
  await expect(form.getByRole("button", { name: "保存する" })).toBeDisabled();
  await form.getByLabel("ゴールの文").fill(edited);
  await form.getByLabel("送る YAML").fill(yaml);
  await form.getByLabel("メモ", { exact: true }).fill(note);
  await saveGoal(page);
  await expect(page.getByRole("heading", { level: 1, name: edited })).toBeVisible();

  // 開き直しても同じ。
  await page.reload();
  await expect(form.getByLabel("ゴールの文")).toHaveValue(edited);
  await expect(form.getByLabel("送る YAML")).toHaveValue(yaml);
  await expect(form.getByLabel("メモ", { exact: true })).toHaveValue(note);
  expect(await getGoal(request, id)).toMatchObject({ title: edited, object: yaml, note });

  // 空の文では保存できない。
  await form.getByLabel("ゴールの文").fill("  ");
  await expect(form.getByText("ゴールの文を入れてください")).toBeVisible();
  await expect(form.getByRole("button", { name: "保存する" })).toBeDisabled();

  // 一覧にも直した文で出て、押すと開く。
  await page.goto("/goals");
  await goalInList(page, edited).getByRole("link", { name: edited }).click();
  await expect(page).toHaveURL(new RegExp(`/goals/${id}$`));
  expect(errors).toEqual([]);
});

test("[192] 2つのタブで同じゴールを保存し、読み直す", async ({ page, context, request }) => {
  const id = await goals.create(request, { title: testName("conflict"), note: "最初" });
  const other = await context.newPage();
  const errors = collectErrors(other);
  await openGoalPage(page, id);
  await openGoalPage(other, id);

  await goalForm(other).getByLabel("メモ", { exact: true }).fill("ほかのタブ");
  await saveGoal(other);
  await goalForm(page).getByLabel("メモ", { exact: true }).fill("このタブ");
  await goalForm(page).getByRole("button", { name: "保存する" }).click();
  const notice = page.getByLabel("ほかのタブで保存されています");
  await expect(notice).toBeVisible();
  expect((await getGoal(request, id)).note, "先に保存したものを上書きしない").toBe("ほかのタブ");

  await notice.getByRole("button", { name: "読み直す" }).click();
  await expect(goalForm(page).getByLabel("メモ", { exact: true })).toHaveValue("ほかのタブ");
  await expect(notice).toHaveCount(0);
  await goalForm(page).getByLabel("メモ", { exact: true }).fill("読み直したあと");
  await saveGoal(page);
  expect((await getGoal(request, id)).note).toBe("読み直したあと");
  expect(errors).toEqual([]);
});

test("[193][194] サブゴールを足す、直す、消す、済みにする", async ({ page, request }) => {
  const errors = collectErrors(page);
  const title = testName("subgoals");
  const id = await goals.create(request, { title });
  await openGoalPage(page, id);
  const add = page.getByRole("button", { name: "サブゴールを足す" });
  for (const [i, text] of ["1つ目", "消すもの", "3つ目"].entries()) {
    await add.click();
    // 空のままでは保存できない。
    await expect(goalForm(page).getByRole("button", { name: "保存する" })).toBeDisabled();
    await subgoalField(page, i + 1).fill(text);
  }
  await saveGoal(page);

  await subgoalField(page, 1).fill("1つ目を直した");
  await page.getByRole("button", { name: "サブゴール 2 を消す" }).click();
  await expect(subgoalList(page).getByRole("listitem")).toHaveCount(2);
  await subgoalDone(page, 2).check();
  await saveGoal(page);

  await page.reload();
  await expect(subgoalField(page, 1)).toHaveValue("1つ目を直した");
  await expect(subgoalField(page, 2)).toHaveValue("3つ目");
  await expect(subgoalDone(page, 1)).not.toBeChecked();
  await expect(subgoalDone(page, 2)).toBeChecked();

  await page.goto("/goals");
  await expect(goalInList(page, title)).toContainText("サブゴール 1/2 済み");

  // 済みを戻せる。
  await openGoalPage(page, id);
  await subgoalDone(page, 2).uncheck();
  await saveGoal(page);
  await page.reload();
  await expect(subgoalDone(page, 2)).not.toBeChecked();
  expect(errors).toEqual([]);
});

test("[196][126][203] ゴールの YAML を送り、記録したトレースがそのゴールに入る", async ({ page, request }) => {
  const errors = collectErrors(page);
  const name = newDeployment("from-goal");
  const title = testName("send");
  const id = await goals.create(request, { title, object: deployment(name, 1) });
  await waitIdle(request);
  await openGoalPage(page, id);
  await page.getByRole("link", { name: "このゴールの YAML を送る" }).click();
  await expect(page).toHaveURL(new RegExp(`/submit\\?goal=${id}$`));
  await expect(page.getByLabel("記録を入れるゴール")).toContainText(`ゴール「${title}」に入ります`);

  // ゴールの YAML がエディタとフォームに入り、種類も選ばれている。テンプレートでは上書きされない。
  await expect(formField(page, "metadata.name")).toHaveValue(name);
  await expect(editorLines(page)).toContainText(new RegExp(`name:\\s${name}`));
  await expect(kindSelect(page).locator("option:checked")).toHaveText("apps/v1 Deployment");
  await chooseOperation(page, "作成");
  await pressSubmit(page, "作成");
  const trace = await waitForTraceOf(request, name, "OPERATION_CREATE");
  expect((await getGoal(request, id)).traces).toEqual([trace.id]);

  // 「ゴールに戻る」で戻ると、トレースの一覧に出て、押すとそのトレースが開く。
  await page.getByLabel("記録を入れるゴール").getByRole("link", { name: "ゴールに戻る" }).click();
  await expect(page).toHaveURL(new RegExp(`/goals/${id}$`));
  const traces = page.getByRole("list", { name: "このゴールのトレース" });
  await expect(traces.getByRole("listitem")).toHaveCount(1);
  await expect(traces.getByRole("listitem")).toContainText("作成");
  await expect(traces.getByRole("listitem")).not.toContainText("記録の途中");
  await traces.getByRole("link", { name: new RegExp(name) }).click();
  await expect(page).toHaveURL(new RegExp(`/traces/${trace.id}$`));
  expect(errors).toEqual([]);
});

/** ゴールを1つ作り、Deployment を送って、そのトレースの記録が終わるまで待つ。 */
async function goalWithTrace(request: APIRequestContext, what: string): Promise<{ id: string; traceId: string }> {
  const id = await goals.create(request, { title: testName(what) });
  const trace = await submitForGoal(request, id, newDeployment(what));
  return { id, traceId: trace.id };
}

test("[191][203] 記録済みのトレースをゴールに入れ、結論を書いて閉じ、もう一度開く", async ({ page, request }) => {
  const errors = collectErrors(page);
  const { traceId } = await goalWithTrace(request, "recorded");
  const id = await goals.create(request, { title: testName("conclude") });
  await openGoalPage(page, id);
  const now = page.getByRole("list", { name: "このゴールの進み具合" }).locator('[aria-current="step"]');
  await expect(now).toContainText("処理を記録する");

  // 保存していない入力は、トレースを入れても消えない。
  await goalForm(page).getByLabel("メモ", { exact: true }).fill("書きかけ");
  await page.getByLabel("記録済みのトレース").selectOption(traceId);
  await page.getByRole("button", { name: "ゴールに入れる" }).click();
  await expect(page.getByRole("list", { name: "このゴールのトレース" }).getByRole("listitem")).toHaveCount(1);
  expect((await getGoal(request, id)).traces).toEqual([traceId]);
  await expect(now).toContainText("トレースをサブゴールに分けて読む");
  await expect(goalForm(page).getByLabel("メモ", { exact: true })).toHaveValue("書きかけ");

  await page.getByRole("button", { name: "サブゴールを足す" }).click();
  await subgoalField(page, 1).fill("読んだこと");
  await subgoalDone(page, 1).check();
  await expect(now).toContainText("結論を書いて、ゴールを閉じる");
  await page.getByRole("button", { name: "結論を書く" }).click();
  await expect(goalForm(page).getByLabel("結論")).toBeFocused();
  await goalForm(page).getByLabel("結論").fill("分かったこと");
  await page.getByRole("button", { name: "ゴールを閉じる" }).click();
  await expect(page.getByRole("button", { name: "ゴールをもう一度開く" })).toBeVisible();
  expect(await getGoal(request, id)).toMatchObject({ closed: true, conclusion: "分かったこと", note: "書きかけ" });
  await expect(page.getByRole("button", { name: "ゴールに入れる" })).toHaveCount(0);

  await page.getByRole("button", { name: "ゴールをもう一度開く" }).click();
  await expect(page.getByRole("button", { name: "ゴールを閉じる" })).toBeVisible();
  expect((await getGoal(request, id)).closed ?? false).toBe(false);
  expect(errors).toEqual([]);
});

const drafts = (page: Page) => page.getByRole("list", { name: "サブゴールの下書き" });

/** 下書きの行の「始まり: #1 … ／ 終わり: #4 …」から、両端のステップの ID を読む。 */
async function draftRange(page: Page, i: number): Promise<{ from: string; to: string }> {
  const text = (await drafts(page).getByRole("listitem").nth(i).innerText()).replace(/\s+/g, " ");
  const m = /始まり: #(\d+) .*終わり: #(\d+) /.exec(text);
  expect(m, `下書きの範囲の表示: ${text}`).not.toBeNull();
  return { from: `s${m?.[1] ?? ""}`, to: `s${m?.[2] ?? ""}` };
}

test("[205][206][195][184][4] トレースから下書きし、範囲を変えて保存し、「読む」で開く", async ({ page, request }) => {
  const errors = collectErrors(page);
  const { id, traceId } = await goalWithTrace(request, "draft");
  await openGoalPage(page, id);
  await page.getByRole("button", { name: "下書きを作る" }).click();
  await expect(drafts(page).getByRole("listitem").first()).toBeVisible();
  const count = await drafts(page).getByRole("listitem").count();
  expect(count, "下書きの数").toBeGreaterThan(1);

  // 始まりと終わりが違う下書きを1つ選び、終わりを始まりと同じステップに縮める。
  const ranges = [];
  for (let i = 0; i < count; i++) {
    ranges.push(await draftRange(page, i));
  }
  const target = ranges.findIndex((r) => r.from !== r.to);
  expect(target, "2つ以上のステップを持つ下書き").toBeGreaterThanOrEqual(0);
  const { from } = ranges[target] as { from: string };
  await page.getByRole("button", { name: `下書き ${target + 1} の範囲を調整する` }).click();
  const dialog = page.getByRole("dialog");
  await dialog.getByLabel("終わりのステップ").selectOption(from);
  await dialog.getByRole("button", { name: "この範囲にする" }).click();
  await expect(dialog).toHaveCount(0);
  expect(await draftRange(page, target)).toEqual({ from, to: from });
  ranges[target] = { from, to: from };

  // サブゴールにする。同じ受け渡しの見出しが並ぶので、見分けられるように文を直してから保存する。
  await page.getByRole("button", { name: "サブゴールにする" }).click();
  await expect(subgoalList(page).getByRole("listitem")).toHaveCount(count);
  for (let i = 0; i < count; i++) {
    await subgoalField(page, i + 1).fill(`区間 ${i + 1}`);
  }
  await saveGoal(page);

  // 保存した範囲は、トレースの並びで from から to まで、抜けも重なりもなくステップを持つ。
  const order = ((await getTrace(request, traceId, true)).steps ?? []).map((s) => s.id);
  const saved = (await getGoal(request, id)).subgoals ?? [];
  expect(saved.map((s) => ({ from: s.steps?.from, to: s.steps?.to }))).toEqual(ranges);
  for (const [i, s] of saved.entries()) {
    const want = order.slice(order.indexOf(s.steps?.from ?? ""), order.indexOf(s.steps?.to ?? "") + 1);
    expect(s.steps?.trace).toBe(traceId);
    expect(s.steps?.stepIds, `区間 ${i + 1} のステップ`).toEqual(want);
  }

  // 開き直してから、それぞれの「読む」を押す。範囲の最初のステップが開き、ページの上にそのサブゴールの名前が出る。
  for (const [i, s] of saved.entries()) {
    await openGoalPage(page, id);
    await page.getByRole("link", { name: `サブゴール ${i + 1} の範囲を読む画面で開く` }).click();
    await expect(page).toHaveURL(new RegExp(`/traces/${traceId}/read/${s.steps?.from}([?#]|$)`));
    await expect(page.getByLabel("開いているゴール")).toHaveText(new RegExp(`サブゴール: 区間 ${i + 1}$`));
    // 範囲の最後のステップでも同じサブゴールが出る。
    await page.goto(`/traces/${traceId}/read/${s.steps?.to}`);
    await expect(readCenter(page)).toBeVisible();
    await expect(page.getByLabel("開いているゴール")).toHaveText(new RegExp(`サブゴール: 区間 ${i + 1}$`));
  }

  // 上のゴールの名前を押すと、ゴールのページに戻る。
  await page.getByLabel("開いているゴール").click();
  await expect(page).toHaveURL(new RegExp(`/goals/${id}$`));
  expect(errors).toEqual([]);
});

test("[207] 下書きで置き換える前に確かめ、下書きを捨てる", async ({ page, request }) => {
  const errors = collectErrors(page);
  const { id } = await goalWithTrace(request, "replace");
  await openGoalPage(page, id);
  await page.getByRole("button", { name: "サブゴールを足す" }).click();
  await subgoalField(page, 1).fill("手で足したもの");
  await page.getByRole("button", { name: "下書きを作る" }).click();
  await expect(drafts(page)).toBeVisible();
  const count = await drafts(page).getByRole("listitem").count();

  await page.getByRole("button", { name: "サブゴールにする" }).click();
  const confirm = page.getByLabel("サブゴールを置き換える");
  await expect(confirm).toContainText("今のサブゴール 1 件を");
  await confirm.getByRole("button", { name: "置き換えない" }).click();
  await expect(subgoalField(page, 1)).toHaveValue("手で足したもの");

  // 下書きを捨てると、下書きだけが消える。
  await page.getByRole("button", { name: "下書きを捨てる" }).click();
  await expect(drafts(page)).toHaveCount(0);
  await expect(subgoalField(page, 1)).toHaveValue("手で足したもの");

  await page.getByRole("button", { name: "下書きを作る" }).click();
  await page.getByRole("button", { name: "サブゴールにする" }).click();
  await confirm.getByRole("button", { name: "置き換える", exact: true }).click();
  await expect(subgoalList(page).getByRole("listitem")).toHaveCount(count);
  await expect(subgoalField(page, 1)).not.toHaveValue("手で足したもの");
  expect((await getGoal(request, id)).subgoals ?? [], "保存するまでは残らない").toEqual([]);
  expect(errors).toEqual([]);
});

/** 横のパネルの「ブレークポイント」タブで、component の fn にブレークポイントを置く。 */
async function placeBreakpoint(page: Page, component: string, fn: string): Promise<void> {
  await page.getByRole("button", { name: "ブレークポイントを置く" }).click();
  const form = page.getByRole("dialog").getByRole("form", { name: "ブレークポイントを置く" });
  await componentSelect(form).selectOption(component);
  await locationInput(form).fill(fn);
  await form.getByRole("button", { name: "置く" }).click();
  await expect(page.getByRole("dialog")).toHaveCount(0);
}

const placed = (page: Page) => page.getByRole("list", { name: "置いたブレークポイント" });

test("[197][200] 「このゴールで読む」を押すと、ブレークポイントがそのゴールのものに替わる", async ({
  page,
  request,
}) => {
  const errors = collectErrors(page);
  const a = await goals.create(request, { title: testName("bp-a") });
  const b = await goals.create(request, { title: testName("bp-b") });
  await readGoal(page, a);
  await expect(page.getByText("ブレークポイントはまだありません")).toBeVisible();
  await placeBreakpoint(page, kcm, quietFn);
  await expect(placed(page)).toContainText(quietFn);
  await expect(placed(page)).toContainText("設定済み");
  expect((await getGoal(request, a)).breakpoints).toHaveLength(1);

  // もう1つのゴールで読むと、プロセスからも一覧からも外れる。前のゴールには残る。
  await readGoal(page, b);
  await expect(page.getByText("ブレークポイントはまだありません")).toBeVisible();
  expect(await breakpointIds(request, kcm, quietFn)).toEqual([]);
  expect((await getGoal(request, a)).breakpoints).toHaveLength(1);
  expect((await getGoal(request, b)).breakpoints ?? []).toEqual([]);

  // 前のゴールで読むと、置き直される。
  await readGoal(page, a);
  await expect(placed(page)).toContainText(quietFn);
  await expect(placed(page)).toContainText("設定済み");
  expect(await breakpointIds(request, kcm, quietFn)).toHaveLength(1);

  // 外すと、ゴールからも消える。
  await placed(page)
    .getByRole("button", { name: / を外す$/ })
    .click();
  await expect(page.getByText("ブレークポイントはまだありません")).toBeVisible();
  expect((await getGoal(request, a)).breakpoints ?? []).toEqual([]);
  expect(errors).toEqual([]);
});

test("[197][200] ゴールのページを開いただけでは、ブレークポイントも止まっているコンポーネントも変えない", async ({
  page,
  request,
}) => {
  const errors = collectErrors(page);
  const titleA = testName("view-a");
  const a = await goals.create(request, { title: titleA });
  const b = await goals.create(request, {
    title: testName("view-b"),
    breakpoints: [{ component: "kube-scheduler", location: { function: "main.main" } }],
  });
  await readGoal(page, a);
  await placeBreakpoint(page, kcm, quietFn);
  await expect(placed(page)).toContainText("設定済み");
  const before = await breakpointIds(request, kcm, quietFn);
  expect(before).toHaveLength(1);

  await openGoalPage(page, b);
  await expect(readButton(page)).toBeVisible();
  await expect(page.getByText(`いま読んでいるゴール「${titleA}」のものです`)).toBeVisible();
  await expect(page.getByRole("note", { name: "ブレークポイントを保存する所" })).toContainText(titleA);
  await expect(placed(page), "読んでいるゴールのブレークポイントが、そのまま出る").toContainText(quietFn);
  expect(await breakpointIds(request, kcm, quietFn), "外して置き直していない").toEqual(before);
  expect(await currentGoalId(request)).toBe(a);

  // 開き直しても、ほかのページから戻っても変わらない。どのページにも、読んでいるゴールの名前が出る。
  await page.reload();
  await expect(readButton(page)).toBeVisible();
  await page.goto("/traces");
  await expect(readingBar(page).getByRole("link", { name: titleA })).toBeVisible();
  expect(await breakpointIds(request, kcm, quietFn)).toEqual(before);
  await readingBar(page).getByRole("link", { name: titleA }).click();
  await expect(page).toHaveURL(new RegExp(`/goals/${a}$`));
  await expect(page.getByText("このゴールを読んでいます", { exact: true })).toBeVisible();
  expect(errors).toEqual([]);
});

test("[197][200] 「やめる」を押すと、ブレークポイントと観測する箇所が元に戻り、ゴールには残る", async ({
  page,
  request,
}) => {
  const errors = collectErrors(page);
  const id = await goals.create(request, { title: testName("leave") });
  const removed = "scheduler-scheduling-cycle";
  await readGoal(page, id);
  await placeBreakpoint(page, kcm, quietFn);
  await expect(placed(page)).toContainText("設定済み");
  await call(request, rpc("ProbeService", "RemoveProbe", { component: "kube-scheduler", id: removed }));
  expect(await unsavedProbeChanges(request)).toEqual([`kube-scheduler ${removed}`]);

  // ゴールのページのボタンでやめる。
  await page.getByRole("button", { name: "このゴールをやめる", exact: true }).click();
  await expect(readButton(page)).toBeVisible();
  await expect(readingBar(page)).toHaveCount(0);
  await expect(page.getByText("ブレークポイントはまだありません")).toBeVisible();
  expect(await currentGoalId(request)).toBeUndefined();
  expect(await breakpointIds(request, kcm, quietFn)).toEqual([]);
  expect(await unsavedProbeChanges(request), "観測する箇所は組み込みのものに戻る").toEqual([]);
  expect((await getGoal(request, id)).breakpoints, "ゴールには残る").toHaveLength(1);

  // また読むと、どちらも元どおりになる。
  await readButton(page).click();
  await expect(placed(page)).toContainText("設定済み");
  expect(await breakpointIds(request, kcm, quietFn)).toHaveLength(1);
  expect(await unsavedProbeChanges(request)).toEqual([`kube-scheduler ${removed}`]);

  // ほかのページの上のボタンでもやめられる。ページの一覧からも外れる。
  await page.goto("/breakpoints");
  await expect(placed(page)).toContainText(quietFn);
  await readingBar(page).getByRole("button", { name: "やめる", exact: true }).click();
  await expect(readingBar(page)).toHaveCount(0);
  await expect(page.getByText("ブレークポイントはまだありません")).toBeVisible();
  expect(await breakpointIds(request, kcm, quietFn)).toEqual([]);
  expect((await getGoal(request, id)).breakpoints).toHaveLength(1);
  expect(errors).toEqual([]);
});

test("[199] 置けなかったブレークポイントの理由を出し、外せる", async ({ page, request }) => {
  const missing = "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).noSuchFunction";
  const id = await goals.create(request, {
    title: testName("bp-failed"),
    breakpoints: [{ component: kcm, location: { function: missing } }],
  });
  await readGoal(page, id);
  expect((await getGoal(request, id)).breakpoints, "置けなくても、場所はゴールに残る").toHaveLength(1);
  const notice = page.getByLabel("置けなかったブレークポイント");
  await expect(notice).toContainText(`${kcm} の ${missing}: この関数が、動いているバイナリにありません`);
  await expect(placed(page)).toContainText("失敗");
  await expect(placed(page).getByRole("note")).toContainText("この関数が、動いているバイナリにありません");
  // 元の英語の文は、開いたときだけ見せる。
  const original = placed(page).getByRole("note").locator("pre");
  await expect(original).toBeHidden();
  await placed(page).getByRole("note").locator("summary").click();
  await expect(original).toContainText("could not find function");
  await placed(page)
    .getByRole("button", { name: / を外す$/ })
    .click();
  await expect(page.getByText("ブレークポイントはまだありません")).toBeVisible();

  // 画面から置こうとしたときも、日本語の理由を出す。
  await page.getByRole("button", { name: "ブレークポイントを置く" }).click();
  const dialog = page.getByRole("dialog");
  await componentSelect(dialog).selectOption(kcm);
  await locationInput(dialog).fill(missing);
  await dialog.getByRole("button", { name: "置く", exact: true }).click();
  const failure = dialog.getByRole("alert", { name: "操作の失敗" });
  await expect(failure).toContainText("この関数が、動いているバイナリにありません");
  await expect(failure.locator("pre")).toBeHidden();
  await page.keyboard.press("Escape");
  await expect(dialog).toHaveCount(0);

  await openGoalPage(page, id);
  await expect(notice).toHaveCount(0);
  expect((await getGoal(request, id)).breakpoints ?? []).toEqual([]);
});

test("[199] 知らないゴールを開くと、理由を出す", async ({ page }) => {
  await page.goto("/goals/check9-no-such-goal");
  await expect(page.getByRole("alert")).toContainText("ゴールが見つかりません");
});

test("[198] 「このゴールで読む」を押すと外れる観測する箇所を知らせ、変更を外して読む", async ({ page, request }) => {
  const errors: string[] = [];
  page.on("pageerror", (e) => errors.push(e.message));
  await call(request, rpc("GoalService", "LeaveGoal"));
  expect(await currentGoalId(request)).toBeUndefined();

  const probe = testName("probe");
  const removed = "scheduler-scheduling-cycle";
  const id = await goals.create(request, { title: testName("unsaved") });
  try {
    await call(
      request,
      rpc("ProbeService", "SetProbe", {
        definition: { id: probe, component: kcm, function: quietFn, stepKind: "scenario-added" },
      }),
    );
    await call(request, rpc("ProbeService", "RemoveProbe", { component: "kube-scheduler", id: removed }));

    await openGoalPage(page, id);
    const notice = page.getByLabel("このゴールで読むと外れる観測する箇所");
    await expect(notice, "開いただけでは知らせない").toHaveCount(0);
    await readButton(page).click();
    await expect(notice).toContainText("次の2件の変更が外れます");
    await expect(notice.getByRole("listitem")).toHaveText([
      `足した ${kcm} の ${probe}（deployment.(*DeploymentController).rollback の入口）`,
      `外した kube-scheduler の ${removed}`,
    ]);
    expect(await currentGoalId(request), "選ぶまでは替えない").toBeUndefined();
    expect(await unsavedProbeChanges(request)).toHaveLength(2);

    await notice.getByRole("button", { name: "変更を外してこのゴールで読む" }).click();
    await expect(notice).toHaveCount(0);
    await expect.poll(() => currentGoalId(request)).toBe(id);
    expect(await unsavedProbeChanges(request)).toEqual([]);
  } finally {
    await cleanUp(request, rpc("ProbeService", "RemoveProbe", { component: kcm, id: probe }));
    await cleanUp(request, rpc("ProbeService", "RestoreProbe", { component: "kube-scheduler", id: removed }));
  }
  expect(errors).toEqual([]);
});

test("[202] ゴールの横のパネルでスナップショットを取り、そのゴールのものだけを出す", async ({ page, request }) => {
  test.setTimeout(20 * 60_000);
  const errors = collectErrors(page);
  const a = await goals.create(request, { title: testName("snap-a") });
  const b = await goals.create(request, { title: testName("snap-b") });
  const empty = page.getByText("このゴールで取ったスナップショットはまだありません。");
  const taken: string[] = [];
  try {
    // デバッガを付けたままでも取れる。
    await readGoal(page, a);
    await placeBreakpoint(page, kcm, quietFn);
    await expect(placed(page)).toContainText("設定済み");
    await page.getByRole("tab", { name: "スナップショット" }).click();
    await expect(empty).toBeVisible();
    const result = page.getByLabel("スナップショットの結果");
    await collectSnapshots(request, taken, async () => {
      await page.getByRole("button", { name: "スナップショットを取る" }).click();
      await expect(result).toBeVisible({ timeout: 5 * 60_000 });
    });
    const snapshot = /スナップショット (\S+) を取りました/.exec(await result.innerText())?.[1] ?? "";
    expect(taken).toEqual([snapshot]);
    const item = page.getByRole("listitem", { name: `スナップショット ${snapshot}`, exact: true });
    await expect(item).toBeVisible();
    expect((await getGoal(request, a)).snapshots).toEqual([snapshot]);
    await page.getByRole("tab", { name: "ブレークポイント" }).click();
    await expect(placed(page), "取ったあとも、ブレークポイントは残る").toContainText("設定済み");
    expect(await breakpointIds(request, kcm, quietFn)).toHaveLength(1);

    // タブは URL に残る。ほかのゴールには出ない。
    await openGoalPage(page, b, "?panel=snapshots");
    await expect(empty).toBeVisible();

    // 取ったあとでも、ゴールの文は競合にならずに保存できる。
    await openGoalPage(page, a, "?panel=snapshots");
    await expect(item).toBeVisible();
    await goalForm(page).getByLabel("メモ", { exact: true }).fill("取ったあと");
    await saveGoal(page);

    await item.getByRole("button", { name: "消す", exact: true }).click();
    await item.getByRole("button", { name: "消してよい" }).click();
    await expect(empty).toBeVisible();
    expect(await snapshotIds(request)).not.toContain(snapshot);
    expect((await getGoal(request, a)).snapshots ?? []).toEqual([]);
  } finally {
    await deleteSnapshots(request, taken);
  }
  expect(errors).toEqual([]);
});

test("[135] トレースの一覧でゴールを選んで記録し、kubectl で送る", async ({ page, request }) => {
  const errors = collectErrors(page);
  const title = testName("record");
  const id = await goals.create(request, { title });
  const name = newDeployment("kubectl");
  await waitIdle(request);
  await page.goto("/traces");
  const control = page.getByRole("region", { name: "画面の外から送るときの記録" });
  await control.getByLabel("トレースを入れるゴール").selectOption({ label: title });
  await control.getByRole("button", { name: "記録を始める" }).click();
  await expect(control.getByRole("link", { name: "記録中のトレースを見る" })).toBeVisible();
  const { traceId = "" } = await recording(request);
  kubectl(["apply", "-f", "-"], deployment(name, 1));
  await control.getByRole("link", { name: "記録中のトレースを見る" }).click();
  await expect(page).toHaveURL(new RegExp(`/traces/${traceId}$`));
  await expect(page.getByRole("list", { name: "ステップ", exact: true })).toContainText("syncDeployment", {
    timeout: 2 * 60_000,
  });
  await page.goto("/traces");
  if ((await recording(request)).recording) {
    await control.getByRole("button", { name: "記録を終える" }).click();
  }
  await waitFinished(request, traceId);
  expect((await getGoal(request, id)).traces).toEqual([traceId]);
  await openGoalPage(page, id);
  await expect(page.getByRole("list", { name: "このゴールのトレース" }).getByRole("listitem")).toHaveCount(1);
  expect(errors).toEqual([]);
});

test("[3][4] クラスタのページから開いていたゴールに戻り、上の並びでゴールの一覧に戻る", async ({ page, request }) => {
  const errors = collectErrors(page);
  const id = await goals.create(request, { title: testName("return") });
  await openGoalPage(page, id, "?panel=snapshots");
  const menu = page.getByRole("navigation", { name: "ページ", exact: true });
  await menu.getByRole("link", { name: "ディスク" }).click();
  await expect(page).toHaveURL(/\/disk$/);
  await menu.getByRole("link", { name: /に戻る$/ }).click();
  await expect(page).toHaveURL(new RegExp(`/goals/${id}\\?panel=snapshots$`));
  await expect(page.getByRole("tab", { name: "スナップショット" })).toHaveAttribute("aria-selected", "true");
  await page
    .getByRole("navigation", { name: "ゴール", exact: true })
    .getByRole("link", { name: "ゴールを選ぶ" })
    .click();
  await expect(page).toHaveURL(/\/goals$/);
  expect(errors).toEqual([]);
});
