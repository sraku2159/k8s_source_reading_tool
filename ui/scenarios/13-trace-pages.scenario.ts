// トレースの一覧、比較、トレースのページのうち、04-trace.scenario.ts にない操作を、本物の kaidoku-dev で確かめる。
// 名前の頭の [番号] は、画面と操作の一覧の番号。送るものと記録は、どのテストも自分で作る。
import { expect, test, type APIRequestContext, type Page } from "@playwright/test";
import { call, cleanUpStep, post, submit, traces } from "./support/api";
import { deleteSnapshots, snapshotWhileSubmitting, traceUrl } from "./support/detail";
import { kubectl } from "./support/kubectl";
import { deployment } from "./support/manifests";
import { collectErrors, expectOriginalOnOpen, testName } from "./support/page";
import { deleteDeployments } from "./support/submit";
import { getTrace, recording, waitForTraceOf, waitIdle } from "./support/trace";
import { rpc } from "./support/rpc";

/** このファイルで作った Deployment とスナップショット。各テストのあとに消す。 */
const created: string[] = [];
const snapshots: string[] = [];

test.afterEach(async ({ request }) => {
  await cleanUpStep(() => waitIdle(request));
  await deleteSnapshots(request, snapshots);
  deleteDeployments(created.splice(0));
});

/** Deployment を作り、そのトレースの記録が終わるまで待って、トレースの ID を返す。 */
async function record(request: APIRequestContext, name: string, replicas: number): Promise<string> {
  await waitIdle(request);
  created.push(name);
  await submit(request, "create", deployment(name, replicas));
  return (await waitForTraceOf(request, name, "OPERATION_CREATE")).id;
}

/** トレースの一覧の「記録を始める」を押し、始まった記録のトレースの ID を返す。 */
async function startFromList(page: Page, request: APIRequestContext): Promise<string> {
  await waitIdle(request);
  await page.goto("/traces");
  const control = page.getByRole("region", { name: "画面の外から送るときの記録" });
  await control.getByRole("button", { name: "記録を始める" }).click();
  await expect(control.getByRole("button", { name: "記録を終える" })).toBeVisible();
  const { traceId = "" } = await recording(request);
  expect(traceId).not.toBe("");
  return traceId;
}

const stepItems = (page: Page) =>
  page.getByRole("list", { name: "ステップ", exact: true }).getByRole("listitem", { name: /^ステップ \d+$/ });

test("[133] トレースの一覧を種類で絞り込み、「すべて出す」で戻す", async ({ page, request }) => {
  const errors = collectErrors(page);
  const id = await record(request, testName("filter"), 1);
  const all = (await traces(request)).length;
  const cards = page.getByRole("list", { name: "トレース", exact: true }).getByRole("listitem");

  await page.goto("/traces?kind=ConfigMap");
  await expect(page.getByLabel("絞り込み")).toContainText("種類が ConfigMap のトレースだけを出しています。");
  // ID は、一覧の上の「最後の記録（トレース …）は…に終わりました」にも出るので、一覧の中だけを見る。
  await expect(cards.filter({ hasText: id })).toHaveCount(0);
  await page.getByRole("link", { name: "すべて出す" }).click();
  await expect(page).toHaveURL(/\/traces$/);
  await expect(page.getByLabel("絞り込み")).toHaveCount(0);
  await expect(cards).toHaveCount(all);

  await page.goto("/traces?kind=Deployment");
  await expect(cards.first()).toBeVisible();
  expect(await cards.count()).toBeLessThanOrEqual(all);
  await expect(cards.filter({ hasNotText: "Deployment" })).toHaveCount(0);
  expect(errors).toEqual([]);
});

test("[140][141][142] 比較で、すべての行とすべてのステップを出し、ステップとトレースを開く", async ({
  page,
  request,
}) => {
  const errors = collectErrors(page);
  // replicas の違う2つなので、Pod の数だけ違う行が出る。
  const a = await record(request, testName("compare-a"), 1);
  const b = await record(request, testName("compare-b"), 3);
  await page.goto(`/traces/compare?a=${encodeURIComponent(a)}&b=${encodeURIComponent(b)}`);
  const counts = page.getByRole("table", { name: "ステップの種類ごとの数" }).getByRole("row");
  await expect(counts.nth(1)).toBeVisible();
  const differing = await counts.count();

  // すべての行を出し、違う行だけに戻す。
  const more = page.getByRole("button", { name: /^すべての行を出す（ほかに \d+ 行）$/ });
  const hidden = Number(/ほかに (\d+) 行/.exec(await more.innerText())?.[1]);
  await more.click();
  await expect(counts).toHaveCount(differing + hidden);
  await page.getByRole("button", { name: "違う行だけを出す" }).click();
  await expect(counts).toHaveCount(differing);

  // すべてのステップを種類ごとに並べる。
  const tables = page.getByRole("table");
  const before = await tables.count();
  await page.getByRole("button", { name: "すべてのステップを種類ごとに並べる" }).click();
  await expect(tables).toHaveCount(before + differing - 1 + hidden);

  // 比較からステップを開き、戻って、トレースを開く。
  const step = page.getByRole("region", { name: "違うステップ" }).getByRole("link").first();
  const stepHref = await step.getAttribute("href");
  await step.click();
  await expect(page).toHaveURL((url) => url.pathname === stepHref);
  await expect(page.getByRole("heading", { name: /^ID s\d+ のステップ$/ })).toBeVisible();
  await page.goBack();
  await page.getByRole("table", { name: "比べたトレース" }).getByRole("link", { name: b }).click();
  await expect(page.getByRole("heading", { name: `トレース ${b}` })).toBeVisible();
  expect(errors).toEqual([]);
});

test("[143][144] ステップの番号は ID と同じで、番号の順と違うときは並べ方の説明が出る", async ({ page, request }) => {
  const errors = collectErrors(page);
  const id = await record(request, testName("order"), 2);
  await page.goto(traceUrl(id));
  await expect(stepItems(page).first()).toBeVisible();

  // 行の番号と、行のリンクの ID が同じ。
  const rows = await stepItems(page).evaluateAll((items) =>
    items.map((li) => ({
      number: li.getAttribute("aria-label")?.replace("ステップ ", "") ?? "",
      href: li.querySelector('a[href*="steps/"]')?.getAttribute("href") ?? "",
    })),
  );
  expect(rows.length).toBeGreaterThan(5);
  for (const { number, href } of rows) {
    expect(href, `ステップ ${number} のリンク`).toMatch(new RegExp(`steps/s${number}$`));
  }
  // 番号が前後していれば説明を出し、番号の順のままなら出さない。
  const numbers = rows.map((r) => Number(r.number));
  const outOfOrder = numbers.some((n, i) => i > 0 && n < numbers[i - 1]);
  await expect(page.getByText("ステップは処理の流れの順に並べています。")).toHaveCount(outOfOrder ? 1 : 0);

  // 開いたページの番号も同じ。
  const last = rows[rows.length - 1];
  await page.goto(`${traceUrl(id)}/steps/s${last.number}`);
  await expect(page.getByRole("heading", { name: `ID s${last.number} のステップ`, exact: true })).toBeVisible();
  expect(errors).toEqual([]);
});

test("[147][148] 画面の外から送った記録を途中で読み直し、基準にした処理のステップを開く", async ({ page, request }) => {
  const errors = collectErrors(page);
  const name = testName("outside");
  const id = await startFromList(page, request);
  await page.goto(traceUrl(id));
  await expect(page.getByRole("heading", { name: `トレース ${id}` })).toBeVisible();
  const reload = page.getByRole("button", { name: "トレースを読み直す" });
  await expect(reload).toBeVisible();
  await expect(page.getByText("で作られた")).toHaveCount(0);

  created.push(name);
  kubectl(["create", "-f", "-"], deployment(name, 1));
  // 記録しているあいだに読み直すと、届いたステップが出る。「…で作られた」は、どの処理を基準にするかを記録が終わってから決める
  // ので、記録の途中には出ない。
  await expect(async () => {
    await reload.click();
    await expect(page.getByRole("list", { name: "ステップ", exact: true }).getByRole("listitem").first()).toBeVisible({
      timeout: 2_000,
    });
  }).toPass({ timeout: 60_000 });

  // 終わると、読み直すボタンは消え、基準にした処理が出る。
  await waitIdle(request);
  await page.reload();
  await expect(page.getByLabel("記録の状態")).toContainText("完了");
  await expect(reload).toHaveCount(0);
  await expect(page.getByText(new RegExp(`で作られた .*${name}`))).toBeVisible();
  const origin = page.getByRole("link", { name: /^ステップ \d+$/ }).first();
  const number = /\d+/.exec(await origin.innerText())?.[0];
  await origin.click();
  await expect(page).toHaveURL(new RegExp(`/steps/s${number}$`));
  expect(errors).toEqual([]);
});

test("[155] くり返しの処理に、何回目かが出る", async ({ page, request }) => {
  const errors = collectErrors(page);
  // replicas が 3 なら、Deployment の sync は Pod の変化のたびにくり返す。
  const id = await record(request, testName("repeat"), 3);
  await page.goto(traceUrl(id));
  const badges = page.getByLabel("繰り返し", { exact: true });
  await expect(badges.first()).toBeVisible();
  const texts = await badges.allInnerTexts();
  const parsed = texts.map((t) => /繰り返し (\d+)\/(\d+) 回目/.exec(t));
  for (const [i, m] of parsed.entries()) {
    expect(m, texts[i]).not.toBeNull();
    expect(Number(m?.[1])).toBeLessThanOrEqual(Number(m?.[2]));
  }
  expect(parsed.some((m) => Number(m?.[1]) === 1)).toBe(true);
  // まとまりは、workqueue が続けて届いた変更をまとめたときだけ出る。出たときは、2件以上の数が付く。
  for (const t of await page.getByLabel("まとまり", { exact: true }).allInnerTexts()) {
    expect(Number(/（(\d+) 件）/.exec(t)?.[1])).toBeGreaterThan(1);
  }
  expect(errors).toEqual([]);
});

test("[156] トレースのスナップショットの行から、一覧のその行を開く", async ({ page, request }) => {
  const errors = collectErrors(page);
  const name = testName("snapshot-row");
  await waitIdle(request);
  created.push(name);
  const { snapshotId, traceId } = await snapshotWhileSubmitting(request, name, snapshots);
  await waitIdle(request);

  await page.goto(traceUrl(traceId));
  await page
    .getByRole("listitem", { name: `スナップショット ${snapshotId}` })
    .getByRole("link")
    .click();
  await expect(page).toHaveURL(/\/snapshots/);
  await expect(page.getByText(snapshotId).first()).toBeVisible();
  expect(errors).toEqual([]);
});

test("[158] 断られた送信のトレースで、失敗したと分かる", async ({ page, request }) => {
  const errors = collectErrors(page);
  const name = testName("refused");
  await waitIdle(request);
  // selector と template のラベルが合わないので、kube-apiserver が断る。
  const manifest = deployment(name, 1).replace(`matchLabels:\n      app: ${name}`, "matchLabels:\n      app: other");
  const res = await post(request, rpc("ObjectService", "SubmitObject", { operation: "create", manifest }));
  expect(res.ok(), "kube-apiserver が断る").toBe(false);
  await waitIdle(request);
  const found = (await traces(request)).find((t) => t.object?.name === name);
  expect(found, "断られた送信のトレースも残る").toBeDefined();
  expect((await getTrace(request, found?.id ?? "")).id).toBe(found?.id);

  await page.goto(traceUrl(found?.id ?? ""));
  await expect(page.getByRole("heading", { name: `トレース ${found?.id}` })).toBeVisible();
  const alert = page.getByRole("alert").filter({ hasText: "この送信に失敗しました" });
  await expect(alert).toContainText("断られたので、オブジェクトは作られていません");
  await expectOriginalOnOpen(alert, "selector");
  // 一覧でも、成功した送信のトレースと見分けられる。
  const badge = page.getByLabel("記録の状態");
  await expect(badge).toContainText("送信に失敗");
  await page.goto("/traces");
  const row = page.getByRole("listitem").filter({ has: page.locator(`a[href$="/${found?.id}"]`) });
  await expect(row.getByLabel("記録の状態")).toContainText("送信に失敗");
  expect(errors).toEqual([]);
});

test("[153][251] 新しいトレースに、Docker の名前解決のアクセスが入らず、いつ消えるかが出る", async ({
  page,
  request,
}) => {
  const errors = collectErrors(page);
  const id = await record(request, testName("retention"), 1);
  const { trace } = await call<{ trace?: { accesses?: { flow?: { original?: { dstIp?: string } } }[] } }>(
    request,
    rpc("TraceService", "GetTrace", { id, includeUnrelated: true }),
  );
  const targets = (trace?.accesses ?? []).map((a) => a.flow?.original?.dstIp ?? "");
  expect(targets.filter((ip) => ip.startsWith("127."))).toEqual([]);

  await page.goto(`/traces/${encodeURIComponent(id)}`);
  await expect(page.getByLabel("いつ消えるか")).toContainText(
    "いま使っているバージョンのトレースなので、まだ消えません。",
  );
  expect(errors).toEqual([]);
});
