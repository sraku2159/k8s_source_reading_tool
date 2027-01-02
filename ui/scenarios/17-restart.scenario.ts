// クラスタの停止と起動、バックエンドの再起動のうち、01-cluster と 03-overview にない操作を、本物の kaidoku-dev で確かめる。
// 名前の頭の [番号] は、画面と操作の一覧の番号。etcd のデータは消さず、終わったら動いている状態に戻す。
import { execFileSync } from "node:child_process";
import { expect, test, type APIRequestContext, type Page } from "@playwright/test";
import { call, cleanUpStep, clusterStatus, post, traces } from "./support/api";
import { ensureClusterRunning, stopCluster, waitRunning } from "./support/cluster";
import {
  clickClusterButton,
  flagLoadedCell,
  flagRow,
  openSettings,
  sampleStates,
  statesOf,
  waitAllState,
} from "./support/component";
import { boxPrefix, deleteSnapshots, resume, stoppedComponents, waitNoRecording } from "./support/detail";
import { componentSelect, snapshotItem } from "./support/detailPage";
import { components, kubeSourceBox, startTimeoutMs } from "./support/env";
import { currentGoalId, GoalBox, readGoal } from "./support/goals";
import { kubectl } from "./support/kubectl";
import { collectErrors, componentState, openOverview, testName } from "./support/page";
import { rpc } from "./support/rpc";
import { recording } from "./support/trace";

const kcm = "kube-controller-manager";

/** kube-controller-manager が起動するときに1回だけ呼ぶ関数。 */
const startupFn = "k8s.io/kubernetes/cmd/kube-controller-manager/app.Run";

const goals = new GoalBox();

/** このファイルで取ったスナップショット。各テストのあとに消す。 */
const snapshots: string[] = [];

test.beforeEach(async ({ request }) => {
  await ensureClusterRunning(request);
  await waitNoRecording(request);
  await goals.start(request);
});

test.afterEach(async ({ request }) => {
  await cleanUpStep(async () => {
    for (const component of await stoppedComponents(request)) {
      await resume(request, component);
    }
  });
  await deleteSnapshots(request, snapshots);
  await goals.finish(request);
  await ensureClusterRunning(request);
});

/** バックエンドを起動し直し、答えるようになるまで待つ。 */
async function restartBackend(request: APIRequestContext): Promise<void> {
  execFileSync("docker", ["restart", kubeSourceBox]);
  await expect(async () => {
    const res = await post(request, rpc("ClusterService", "GetStatus"));
    expect(res.status()).toBe(200);
  }).toPass({ timeout: 2 * 60_000, intervals: [1_000, 2_000] });
}

/** 全体図で「起動を最初から記録する」を選び、確認を通して起動する。前と同じバージョンで起動する。 */
async function startWithRecording(page: Page): Promise<void> {
  const controls = page.getByRole("region", { name: "クラスタの操作" });
  await controls.getByRole("checkbox", { name: "起動を最初から記録する" }).check();
  await clickClusterButton(page, "クラスタを起動");
}

test("[37][212][223][69][35][36][40][149] 停止しているあいだの案内と失敗の文を見てから、起動を最初から記録する", async ({
  page,
  request,
}) => {
  test.setTimeout(2 * startTimeoutMs);
  const errors = collectErrors(page);
  const before = new Set((await traces(request)).map((t) => t.id));
  const pods = kubectl(["get", "namespaces", "-o", "name"]);
  await openOverview(page);
  await clickClusterButton(page, "クラスタを停止");
  await waitAllState(request, "stopped", startTimeoutMs);
  for (const name of components) {
    await expect(componentState(page, name)).toHaveText("停止");
  }

  // 動いていないコンポーネントは、ブレークポイントを置くフォームで案内を出す。
  await page.goto("/breakpoints");
  await page.getByRole("button", { name: "ブレークポイントを置く", exact: true }).click();
  const form = page.getByRole("dialog").getByRole("form", { name: "ブレークポイントを置く" });
  await componentSelect(form).selectOption(kcm);
  await expect(form.getByRole("note", { name: "動いていないコンポーネントの案内" })).toContainText(kcm);

  // 設定値の表は読めるが、起動時に読んだ値はない。
  const settings = await openSettings(page, kcm);
  await expect(settings).toContainText("コンポーネントが動いていないので、起動時に読んだ値はありません。");
  await expect(flagLoadedCell(flagRow(page, "leader-elect"))).toHaveText("—");

  // スナップショットは取れず、理由が出る。
  await page.goto("/snapshots");
  await page.getByRole("button", { name: "スナップショットを取る" }).click();
  const failure = page.getByRole("alert", { name: "スナップショットの失敗" });
  await expect(failure).toBeVisible({ timeout: 60_000 });
  await expect(failure).toContainText(/[ぁ-ん]/);

  // 起動を最初から記録する。起動が終わると記録も終わり、起動の記録が1つ増える。
  await openOverview(page);
  await startWithRecording(page);
  await waitRunning(request);
  await waitNoRecording(request);
  const { traces: all = [] } = await call<{ traces?: { id: string; startup?: string[] }[] }>(
    request,
    rpc("TraceService", "ListTraces"),
  );
  const added = all.filter((t) => !before.has(t.id));
  expect(added).toHaveLength(1);
  expect([...(added[0].startup ?? [])].sort()).toEqual([...components].sort());
  await page.goto(`/traces/${encodeURIComponent(added[0].id)}`);
  await expect(page.getByLabel("記録の状態")).toContainText("完了");
  const progress = page.getByRole("region", { name: "コンポーネントごとの最後のステップ" });
  for (const name of components) {
    await expect(progress).toContainText(name);
  }
  // 停止と起動では、etcd のデータは消えない。
  expect(kubectl(["get", "namespaces", "-o", "name"])).toBe(pods);
  // スナップショットの失敗の応答は、ブラウザがコンソールに出すので除く。
  expect(errors.filter((e) => !/status of (4|5)\d\d/.test(e))).toEqual([]);
});

test("[201][213] 停止しているあいだに置いたブレークポイントで、起動のときに止まる", async ({ page, request }) => {
  test.setTimeout(2 * startTimeoutMs);
  const errors = collectErrors(page);
  await stopCluster(request);
  await waitAllState(request, "stopped", startTimeoutMs);
  const id = await goals.create(request, {
    title: testName("startup-breakpoint"),
    breakpoints: [{ component: kcm, location: { function: startupFn } }],
  });
  await call(request, rpc("GoalService", "OpenGoal", { id }));

  await page.goto("/breakpoints");
  const placed = page.getByRole("list", { name: "置いたブレークポイント" });
  await expect(placed).toContainText(startupFn);
  await expect(placed).toContainText("準備中");
  await expect(placed).toContainText("起動したときに置きます");

  // 全体図から、前と同じバージョンで起動する。止まるまで起動は終わらないので、終わるのを待たずにページを移る。
  await openOverview(page);
  await page.getByRole("region", { name: "クラスタの操作" }).getByRole("button", { name: "クラスタを起動" }).click();
  const confirm = page.getByRole("dialog", { name: "起動の前の確認" });
  await confirm.getByRole("button", { name: "この内容で起動" }).click();
  await expect.poll(async () => (await clusterStatus(request)).operation, { timeout: 60_000 }).not.toBe("");

  // main から呼ばれた所で止まり、スタックが読める。
  await page.goto("/breakpoints");
  const stop = page.getByRole("listitem", { name: `止まっている ${kcm}` });
  await expect(stop).toBeVisible({ timeout: startTimeoutMs });
  await expect(placed).toContainText("設定済み");
  await expect(stop.getByRole("list", { name: `${kcm} のスタック` })).toContainText("app.Run", { timeout: 60_000 });
  await stop.getByRole("button", { name: "続ける" }).click();
  await expect(stop).toHaveCount(0);
  await waitRunning(request);
  expect(errors).toEqual([]);
});

test("[250][224] 記録の途中でバックエンドを再起動しても、クラスタ、ゴール、トレース、スナップショットは残り、記録は途中で終わったと出る", async ({
  page,
  request,
}) => {
  test.setTimeout(10 * 60_000);
  const id = await goals.create(request, { title: testName("backend-restart") });
  await call(request, rpc("GoalService", "OpenGoal", { id }));
  const { snapshot } = await call<{ snapshot?: { id: string } }>(request, rpc("SnapshotService", "TakeSnapshot"));
  const snapshotId = snapshot?.id ?? "";
  snapshots.push(snapshotId);
  const { traceId = "" } = await call<{ traceId?: string }>(request, rpc("TraceService", "StartRecording"));
  expect((await recording(request)).recording).toBe(true);
  const edits = (await clusterStatus(request)).components.map((c) => c.component).sort();
  const known = (await traces(request)).map((t) => t.id);

  await restartBackend(request);

  // クラスタは止まらず、ゴールもトレースも残る。
  await waitRunning(request, 2 * 60_000);
  expect((await clusterStatus(request)).components.map((c) => c.component).sort()).toEqual(edits);
  expect((await traces(request)).map((t) => t.id)).toEqual(expect.arrayContaining(known));
  // 読んでいるゴールは保存しない（ui.proto の GoalService の説明）。再起動のあとは、「このゴールで読む」を押すと、また替わる。
  expect(await currentGoalId(request)).toBeUndefined();
  await readGoal(page, id);
  await expect.poll(() => currentGoalId(request)).toBe(id);

  // 記録は続いておらず、そのトレースは「記録中」のままにならない。
  expect((await recording(request)).recording ?? false).toBe(false);
  await page.goto(`/traces/${encodeURIComponent(traceId)}`);
  await expect(page.getByRole("heading", { name: `トレース ${traceId}` })).toBeVisible();
  await expect(page.getByLabel("記録の状態")).not.toContainText("記録中");
  await expect(page.getByRole("button", { name: "トレースを読み直す" })).toHaveCount(0);

  // 再起動の前に取ったスナップショットは、一覧に残り、開ける。
  await page.goto("/snapshots");
  await snapshotItem(page, snapshotId)
    .getByRole("link", { name: `${kcm} のダンプの goroutine を見る` })
    .click();
  await expect(page.getByLabel("goroutine の数")).toContainText("goroutine は", { timeout: 5 * 60_000 });

  // ディスクのページも、再起動の直後から読める。
  await page.goto("/disk");
  await expect(page.getByRole("region", { name: "ディスクの空き" })).toBeVisible({ timeout: 2 * 60_000 });
  await expect(page.getByRole("alert")).toHaveCount(0);
});

test("[250] バックエンドを起動し直したあと、同じバージョンで起動すると、ビルドし直さない", async ({
  page,
  request,
}) => {
  test.setTimeout(2 * startTimeoutMs);
  // このツールを新しくしたあとの1回目は、前のビルドの記録がないので、ビルドし直す。1回起動して、記録を作る。
  await openOverview(page);
  await clickClusterButton(page, "クラスタを起動");
  await waitRunning(request);

  await restartBackend(request);
  await waitRunning(request, 2 * 60_000);
  await openOverview(page);
  const sampler = sampleStates(request, 200);
  await clickClusterButton(page, "クラスタを起動");
  await waitRunning(request);
  const samples = await sampler.stop();
  for (const name of components) {
    const seen = [...statesOf(samples, name)];
    expect(seen, `${name} は起動し直している`).toContain("initializing");
    expect(seen, `${name} はビルドしていない`).not.toContain("building");
  }
});

test("1つのコンテナのエージェントにつながらなくても、ほかの状態は読め、戻ると「停止」になる", async ({ page }) => {
  test.setTimeout(2 * startTimeoutMs);
  const scheduler = "kube-scheduler";
  const others = components.filter((c) => c !== scheduler);
  const box = `${boxPrefix}${scheduler}-0`;
  await openOverview(page);
  await expect(componentState(page, scheduler)).toHaveText("起動中");
  const notice = page.getByRole("alert").filter({ hasText: "状態を読めないコンポーネントがあります" });
  execFileSync("docker", ["stop", box]);
  try {
    // 開いたままのページにも、読み直さなくても出る。
    await expect(notice).toContainText(scheduler, { timeout: 60_000 });
    await expect(componentState(page, scheduler)).toHaveText("不明");
    for (const name of others) {
      await expect(componentState(page, name)).toHaveText("起動中");
    }
  } finally {
    execFileSync("docker", ["start", box]);
  }
  await expect(componentState(page, scheduler)).toHaveText("停止", { timeout: 2 * 60_000 });
  await expect(notice).toHaveCount(0);
});
