// 詳しく記録する関数、スナップショット、ブレークポイント、観測する箇所のうち、05-detail.scenario.ts にない操作を、本物の
// kaidoku-dev で確かめる。名前の頭の [番号] は、画面と操作の一覧の番号。足したものは、失敗したときも最後に戻す。
import { expect, test, type APIRequestContext } from "@playwright/test";
import { call, cleanUp } from "./support/api";
import { waitRunning } from "./support/cluster";
import {
  captures,
  deleteDeployments,
  deleteSnapshots,
  firstStepOf,
  lineBreakpointIds,
  releaseBreakpoints,
  releaseLineBreakpoints,
  snapshotWhileSubmitting,
  stepUrl,
  submitAndWait,
  syncDeploymentFile,
  syncDeploymentFn,
  waitNoRecording,
  withDetailedFunction,
} from "./support/detail";
import { componentSelect, openFinishedTrace, setBreakpoint, snapshotItem } from "./support/detailPage";
import { cleanupKubeconfig } from "./support/kubectl";
import { collectErrors, testName } from "./support/page";
import { codeUrl, sourceLine, sourcePane } from "./support/source";
import { getTrace } from "./support/trace";
import { rpc } from "./support/rpc";

const kcm = "kube-controller-manager";

/** syncDeployment から毎回呼ばれる関数。前から指定してあるかもしれない syncDeployment の指定を変えないように、これを使う。 */
const helperFn = "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).getReplicaSetsForDeployment";
const helperShort = "deployment.(*DeploymentController).getReplicaSetsForDeployment";

/** このファイルで作った Deployment。最後に kubectl で消す。 */
const created: string[] = [];

function newName(what: string): string {
  const name = testName(what);
  created.push(name);
  return name;
}

test.afterAll(() => {
  deleteDeployments(created);
  cleanupKubeconfig();
});

/** ProbeService.ListProbes の1つの観測する箇所のうち、ここで使う所。 */
interface ListedProbe {
  definition?: { id?: string };
  added?: boolean;
  removed?: boolean;
}

async function detailedLimit(request: APIRequestContext, fn: string): Promise<number | undefined> {
  const res = await call<{ functions?: { component?: string; function?: string; limit?: number }[] }>(
    request,
    rpc("DetailedFunctionService", "ListDetailedFunctions"),
  );
  return res.functions?.find((f) => f.component === kcm && f.function === fn)?.limit;
}

/** 観測する箇所 probe のステップの、名前が fn で終わる関数のフレームの、ファイルと行（protojson の int64 なので文字列）。 */
async function framePlaceOf(
  request: APIRequestContext,
  traceId: string,
  probe: string,
  fn: string,
): Promise<{ file: string; line: string }> {
  const step = (await getTrace(request, traceId, true)).steps?.find((s) => s.probe === probe);
  const frames = (step as { stack?: { function?: string; file?: string; line?: string }[] } | undefined)?.stack ?? [];
  const { file = "", line = "" } = frames.find((f) => f.function?.endsWith(fn)) ?? {};
  expect(Number(line), `${probe} のステップの行`).toBeGreaterThan(0);
  return { file, line };
}

test("[165][217][157][225][227] ステップから関数を指定し、回数を変えて記録し、トレースから開いて、画面で消す", async ({
  page,
  request,
}) => {
  test.setTimeout(20 * 60_000);
  const errors = collectErrors(page);
  const before = new Set((await captures(request)).map((c) => c.id));
  await withDetailedFunction(request, kcm, helperFn, async () => {
    // 関数の流れの「詳しく記録する」を押すと、コンポーネントと関数が入ったフォームが開く。
    const first = await submitAndWait(request, newName("from-step"));
    const step = await firstStepOf(request, first.id, "kcm-deployment-sync");
    await page.goto(stepUrl(first.id, step.id));
    await page
      .getByRole("link", { name: /syncDeployment を詳しく記録する$/ })
      .first()
      .click();
    await expect(page).toHaveURL(/\/detailed-functions\?/);
    const form = page.getByRole("dialog").getByRole("form", { name: "詳しく記録する関数を指定する" });
    await expect(componentSelect(form)).toHaveValue(kcm);
    await expect(form.getByLabel("関数", { exact: true })).toHaveValue(/syncDeployment$/);
    await form.getByLabel("関数", { exact: true }).fill(helperFn);
    await form.getByRole("button", { name: "指定する" }).click();
    const item = page.getByRole("listitem", { name: `${kcm} の ${helperShort}` });
    await expect(item).toBeVisible();

    // 取る回数を 2 に変える。開き直しても残る。
    const limit = item.getByRole("combobox", { name: `${helperShort} のスナップショットを取る回数` });
    await limit.selectOption("2");
    await expect.poll(() => detailedLimit(request, helperFn)).toBe(2);
    await page.goto("/detailed-functions");
    await expect(limit).toHaveValue("2");

    // 送ると、選んだ回数まで取り、トレースのページから開ける。
    const trace = await submitAndWait(request, newName("limit"), 3);
    const taken = (await captures(request)).filter((c) => !before.has(c.id) && c.function === helperFn);
    expect(taken.length).toBe(2);
    await openFinishedTrace(page, trace.id);
    const id = taken[0].id;
    await page.getByRole("link", { name: `スナップショット ${id} の goroutine を見る` }).click();
    await expect(page).toHaveURL(new RegExp(`/snapshots/captures/${encodeURIComponent(id)}`));
    await expect(page.getByLabel("goroutine の数")).toContainText("goroutine は", { timeout: 5 * 60_000 });
    await expect(page.getByText("この関数を呼んだ goroutine")).toBeVisible();

    // 一覧から消す。もう1つは残り、トレースには消したことが出る。
    await page.goto("/snapshots");
    const row = page.getByRole("listitem", { name: `関数の入口のスナップショット ${id}`, exact: true });
    await row.getByRole("button", { name: "消す", exact: true }).click();
    await row.getByRole("button", { name: "消してよい" }).click();
    await expect(row).toHaveCount(0);
    const left = (await captures(request)).map((c) => c.id);
    expect(left).not.toContain(id);
    expect(left).toContain(taken[1].id);
    await page.goto(`/traces/${trace.id}`);
    await expect(page.getByRole("listitem", { name: `関数の入口のスナップショット ${id}`, exact: true })).toBeVisible();
  });
  expect(errors).toEqual([]);
});

test("[220][221] スナップショットの goroutine を絞り込み、スタックを開き直してから値を読む", async ({
  page,
  request,
}) => {
  test.setTimeout(20 * 60_000);
  const errors = collectErrors(page);
  const taken: string[] = [];
  try {
    const { snapshotId } = await snapshotWhileSubmitting(request, newName("filter-goroutines"), taken);
    await page.goto("/snapshots");
    await snapshotItem(page, snapshotId)
      .getByRole("link", { name: `${kcm} のダンプの goroutine を見る` })
      .click();
    const count = page.getByLabel("goroutine の数");
    await expect(count).toContainText("goroutine は", { timeout: 5 * 60_000 });
    const total = Number(/goroutine は (\d+) 個/.exec(await count.innerText())?.[1]);

    // 関数の名前で絞り込む。どの行にも、その名前がある。
    await page.getByRole("searchbox", { name: "絞り込み" }).fill("workqueue");
    await expect(count).toContainText(`${total} 個のうち`);
    const matched = Number(/のうち (\d+) 個が一致/.exec(await count.innerText())?.[1]);
    expect(matched).toBeGreaterThan(0);
    expect(matched).toBeLessThan(total);
    const items = page.getByRole("list", { name: "goroutine", exact: true }).getByRole("listitem");
    await expect(items.first()).toBeVisible();
    await expect(items.filter({ hasNotText: /workqueue/i })).toHaveCount(0);

    // スタックを開き、開き直してから、引数とローカル変数を読む。
    await items
      .first()
      .getByRole("button", { name: /を開く$/ })
      .click();
    const stack = page.getByRole("list", { name: /^goroutine \d+ のスタック$/ });
    await expect(stack).toBeVisible({ timeout: 2 * 60_000 });
    await page.getByRole("button", { name: "スタックを開き直す" }).click();
    await expect(stack).toBeVisible({ timeout: 2 * 60_000 });
    await stack
      .getByRole("button", { name: /の引数とローカル変数$/ })
      .first()
      .click();
    await expect(stack.getByRole("list", { name: /^(引数|ローカル変数)$/ }).first()).toBeVisible();
    await expect(page.getByText("この値はもう読めません")).toHaveCount(0);

    // 一致するものがないときは 0 個と出る。
    await page.getByRole("searchbox", { name: "絞り込み" }).fill("check9-no-such-function");
    await expect(count).toContainText(`${total} 個のうち 0 個が一致しました`);
  } finally {
    await deleteSnapshots(request, taken);
  }
  expect(errors).toEqual([]);
});

test("[214] 観測する箇所と同じ行にブレークポイントを置くと、止まらないと知らせる", async ({ page, request }) => {
  const errors = collectErrors(page);
  // 観測する箇所のうち、行で置くものの場所を、トレースのステップから読む。
  const trace = await submitAndWait(request, newName("overlap"));
  const probe = "kcm-deployment-sync-got";
  const place = await framePlaceOf(request, trace.id, probe, ".syncDeployment");
  const at = `${place.file}:${place.line}`;
  try {
    await setBreakpoint(page, kcm, at);
    const note = page.getByRole("note", { name: /^ブレークポイント .+ の通知$/ }).filter({ hasText: probe });
    await expect(note).toContainText("この行には観測する箇所があるので止まりません。1行ずらしてください");
    const item = page
      .getByRole("list", { name: "置いたブレークポイント" })
      .getByRole("listitem")
      .filter({ hasText: at });
    await item.getByRole("button", { name: /を外す$/ }).click();
    await expect(item).toHaveCount(0);
  } finally {
    const { breakpoints = [] } = await call<{
      breakpoints?: { id: string; component?: string; location?: { file?: string; line?: string | number } }[];
    }>(request, rpc("BreakpointService", "ListBreakpoints"));
    for (const b of breakpoints) {
      if (b.component === kcm && `${b.location?.file}:${b.location?.line}` === at) {
        await cleanUp(request, rpc("BreakpointService", "ClearBreakpoint", { id: b.id }));
      }
    }
    await releaseBreakpoints(request, kcm, "");
    await waitRunning(request);
  }
  expect(errors).toEqual([]);
});

test("ソースコードのページの行番号の左を、キーボードだけで操作してブレークポイントを置いて外す", async ({
  page,
  request,
}) => {
  const errors = collectErrors(page);
  const first = await submitAndWait(request, newName("gutter-keys"));
  const line = Number((await framePlaceOf(request, first.id, "kcm-deployment-sync", ".syncDeployment")).line);
  await page.goto(codeUrl(kcm, syncDeploymentFile, line));
  const pane = sourcePane(page);
  const gutter = (n: number) =>
    sourceLine(pane, n).getByRole("button", { name: /行目(に|の)ブレークポイントを(置く|外す)$/ });
  const notes = pane.getByRole("group", { name: "行番号の左のブレークポイント" });
  try {
    // 置いたものの一覧を読み終えるまでは、押しても何もしない。
    await expect(notes).toContainText("行番号の左を押すと");
    // 関数の宣言のすぐ上はコメントの行なので、置かずに理由を出す。
    await gutter(line).focus();
    await page.keyboard.press("ArrowUp");
    await expect(gutter(line - 1)).toBeFocused();
    await page.keyboard.press("Enter");
    await expect(notes.getByRole("status")).toContainText("空行とコメントの行には、ブレークポイントを置けません。");
    expect(await lineBreakpointIds(request, kcm, syncDeploymentFile)).toEqual([]);

    await page.keyboard.press("ArrowDown");
    await page.keyboard.press("ArrowDown");
    await page.keyboard.press("Enter");
    await expect(gutter(line + 1)).toHaveAttribute("aria-pressed", "true");
    await expect(notes.getByRole("status")).toContainText(`${line + 1} 行目: ブレークポイントがあります。`);
    expect(await lineBreakpointIds(request, kcm, syncDeploymentFile)).toHaveLength(1);

    await page.keyboard.press("Enter");
    await expect(notes.getByRole("status")).toContainText("ブレークポイントを外しました");
    await expect(gutter(line + 1)).toHaveAttribute("aria-pressed", "false");
    expect(await lineBreakpointIds(request, kcm, syncDeploymentFile)).toEqual([]);
  } finally {
    await releaseLineBreakpoints(request, kcm, syncDeploymentFile);
    await waitRunning(request);
  }
  expect(errors).toEqual([]);
});

test("[101][102] 取り出す値を増やしてから消し、説明を付けて足す", async ({ page, request }) => {
  const errors = collectErrors(page);
  const id = testName("described");
  await waitNoRecording(request);
  try {
    await page.goto(`/components/${kcm}/probes`);
    const form = page.getByRole("form", { name: "観測する箇所を足す" });
    await form.getByLabel("ID", { exact: true }).fill(id);
    await form.getByLabel("関数", { exact: true }).fill(helperFn);
    await form.getByRole("radio", { name: "関数の入口" }).check();
    await form.getByLabel("ステップの種類", { exact: true }).fill("check9-described");
    await form.getByLabel("説明", { exact: true }).fill("持っている ReplicaSet を選ぶ。");
    const rows = [
      ["namespace", "d.ObjectMeta.Namespace"],
      ["wrong", "d.NoSuchField"],
      ["name", "d.ObjectMeta.Name"],
    ];
    const names = form.getByRole("textbox", { name: /^取り出す値 \d+ の名前$/ });
    while ((await names.count()) < rows.length) {
      await form.getByRole("button", { name: "取り出す値を増やす" }).click();
    }
    for (const [i, [name, expr]] of rows.entries()) {
      await form.getByLabel(`取り出す値 ${i + 1} の名前`).fill(name);
      await form.getByLabel(`取り出す値 ${i + 1} の式`).fill(expr);
    }
    // 真ん中の1つを消すと、後ろの値がそのまま前に詰まる。
    await form.getByRole("button", { name: "取り出す値 2 を消す" }).click();
    await expect(names).toHaveCount(2);
    await expect(form.getByLabel("取り出す値 2 の名前")).toHaveValue("name");
    await expect(form.getByLabel("取り出す値 2 の式")).toHaveValue("d.ObjectMeta.Name");
    await form.getByRole("button", { name: "足す", exact: true }).click();
    await expect(page.getByRole("status")).toHaveText(`${id} を足しました。`);

    const { probes = [] } = await call<{
      probes?: { definition?: { id?: string; description?: string; extract?: { name?: string; expr?: string }[] } }[];
    }>(request, rpc("ProbeService", "ListProbes", { component: kcm }));
    const added = probes.find((p) => p.definition?.id === id)?.definition;
    expect(added?.description).toBe("持っている ReplicaSet を選ぶ。");
    expect(added?.extract?.map((e) => e.name)).toEqual(["namespace", "name"]);

    // 送ると、消していない2つの値だけがステップに付く。
    const name = newName("described-send");
    const trace = await submitAndWait(request, name);
    const step = (await getTrace(request, trace.id, true)).steps?.find((s) => s.probe === id);
    expect((step as { extracted?: Record<string, string> } | undefined)?.extracted).toEqual({
      namespace: "default",
      name,
    });

    await page.getByRole("button", { name: `${id} を外す` }).click();
    await expect(page.getByRole("status")).toHaveText(`${id} を外しました。`);
  } finally {
    await cleanUp(request, rpc("ProbeService", "RemoveProbe", { component: kcm, id }));
  }
  expect(errors).toEqual([]);
});

test("[93][98] 組み込みの定義をコピーして足し、外すと、組み込みの定義に戻る", async ({ page, request }) => {
  const errors = collectErrors(page);
  const id = "kcm-deployment-sync-got";
  const kind = "check9-replaced";
  const listed = async () => {
    const { probes = [] } = await call<{ probes?: ListedProbe[] }>(
      request,
      rpc("ProbeService", "ListProbes", {
        component: kcm,
      }),
    );
    return probes.filter((p) => p.definition?.id === id);
  };
  await waitNoRecording(request);
  const [before] = await listed();
  expect(before, `${id} が組み込みの定義の一覧にない`).toMatchObject({ definition: { id } });
  expect(before?.added ?? false, `${id} の代わりが、前から足してある`).toBe(false);
  try {
    await page.goto(`/components/${kcm}/probes`);
    const item = page.getByRole("listitem", { name: id, exact: true });
    await item.getByRole("button", { name: `${id} をコピーして足す` }).click();
    const form = page.getByRole("form", { name: "観測する箇所を足す" });
    await form.getByLabel("ステップの種類", { exact: true }).fill(kind);
    await form.getByRole("button", { name: "足す", exact: true }).click();
    await expect(page.getByRole("status")).toHaveText(`${id} を足しました。`);
    await expect(item).toContainText("同じ ID の組み込みの代わり");

    // 足した定義だけが外れて、組み込みの定義は外れない（Mac の9回目の確認で、組み込みまで外れたままになった）。
    await item.getByRole("button", { name: `${id} を外す` }).click();
    await expect(page.getByRole("status")).toHaveText(
      `足した ${id} を外しました。同じ ID の組み込みの定義が、一覧に戻りました。`,
    );
    await expect(item).toContainText("（組み込み）");
    await expect(item.getByRole("button", { name: `${id} を外す` })).toBeVisible();
    expect(await listed()).toEqual([before]);

    // 次の送信では、組み込みの定義で記録する。
    const trace = await submitAndWait(request, newName("builtin-back"));
    const step = (await getTrace(request, trace.id, true)).steps?.find((s) => s.probe === id);
    expect(step, `${id} のステップがない`).toBeDefined();
    expect(step?.kind).not.toBe(kind);
  } finally {
    const [now] = await listed();
    if (now?.added) {
      await cleanUp(request, rpc("ProbeService", "RemoveProbe", { component: kcm, id }));
    } else if (now?.removed) {
      await cleanUp(request, rpc("ProbeService", "RestoreProbe", { component: kcm, id }));
    }
  }
  expect(errors).toEqual([]);
});

test("[96][99] 関数の中の行を観測する定義を足すと、一覧に位置が出て、送ったときに記録される", async ({
  page,
  request,
}) => {
  const errors = collectErrors(page);
  const id = testName("line-probe");
  // 行で置いてある組み込みの定義と同じ行に置く（命令のある行を、本物のトレースから読む）。
  const first = await submitAndWait(request, newName("line-source"));
  const place = await framePlaceOf(request, first.id, "kcm-deployment-sync-got", ".syncDeployment");
  try {
    await page.goto(`/components/${kcm}/probes`);
    const form = page.getByRole("form", { name: "観測する箇所を足す" });
    await form.getByLabel("ID", { exact: true }).fill(id);
    await form.getByLabel("関数", { exact: true }).fill(syncDeploymentFn);
    await form.getByRole("radio", { name: "関数の中の行" }).check();
    await form.getByLabel("ファイル", { exact: true }).fill(place.file);
    await form.getByLabel("行", { exact: true }).fill(place.line);
    await form.getByLabel("ステップの種類", { exact: true }).fill("check9-line");
    await form.getByLabel("取り出す値 1 の名前").fill("key");
    await form.getByLabel("取り出す値 1 の式").fill("key");
    await form.getByRole("button", { name: "足す", exact: true }).click();
    await expect(page.getByRole("status")).toHaveText(`${id} を足しました。`);
    const item = page.getByRole("listitem", { name: id, exact: true });
    await expect(item).toContainText("足したもの");
    await expect(item).toContainText(place.line);
    await expect(page.getByLabel(`${id} を置けない理由`)).toHaveCount(0);

    const name = newName("line-send");
    const trace = await submitAndWait(request, name);
    const steps = (await getTrace(request, trace.id, true)).steps?.filter((s) => s.probe === id) ?? [];
    expect(steps.map((s) => (s as { extracted?: Record<string, string> }).extracted?.key)).toContain(`default/${name}`);
  } finally {
    await cleanUp(request, rpc("ProbeService", "RemoveProbe", { component: kcm, id }));
  }
  expect(errors).toEqual([]);
});
