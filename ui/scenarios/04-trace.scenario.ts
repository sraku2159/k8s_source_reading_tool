// 受入条件の「データの追跡とソースコードリーディングの受入条件」（docs/requirements.md）のうち、トレースの形、関連付け、
// 全体図の強調、関係する処理だけ、同じ形、kubectl apply、比較の行を、本物の kaidoku-dev を相手に試す。
// スタック、値、関数の流れ、詳しく記録する関数、ブレークポイント、スナップショット、観測する箇所の足し外し、ソースコード、
// 追跡の負荷の行は、ほかのシナリオのファイルで扱う。
// トレースの中身は GetTrace の応答（support/trace.ts）で数え、画面にも同じものが出ることを確かめる。
import { expect, test, type APIRequestContext, type Page } from "@playwright/test";
import { call, cleanUpStep, submit } from "./support/api";
import { deploymentPathComponents, namePrefix } from "./support/env";
import { kubectl } from "./support/kubectl";
import { deployment } from "./support/manifests";
import { collectErrors, openOverview, testName, uniqueSuffix } from "./support/page";
import { deleteDeployments, formField, openKind, pressSubmit, resultValue } from "./support/submit";
import {
  etcdKeyRevisions,
  getTrace,
  mentions,
  missingCounts,
  shapeDiff,
  shapeOf,
  stepNumber,
  stepsOf,
  waitFinished,
  waitForTraceOf,
  waitIdle,
  type LinkJson,
  type StepJson,
  type TraceJson,
} from "./support/trace";
import { rpc } from "./support/rpc";

/** このファイルで作った Deployment。各テストのあとに消す。 */
const created: string[] = [];

test.afterEach(async ({ request }) => {
  // 記録の途中に消すと、その記録に入るので、記録が終わってから消す。
  await cleanUpStep(() => waitIdle(request));
  deleteDeployments(created.splice(0));
});

/** 画面のデータの送信で、テンプレートの Deployment を name と replicas に変えて作成し、送信の結果の resourceVersion を返す。 */
async function sendFromUi(page: Page, request: APIRequestContext, name: string, replicas = 3): Promise<string> {
  await waitIdle(request);
  await openKind(page, "apps/v1 Deployment");
  await formField(page, "metadata.name").fill(name);
  // ほかの Deployment と selector が重ならないよう、ラベルも名前にする。
  await formField(page, "spec.selector.matchLabels.app").fill(name);
  await formField(page, "spec.template.metadata.labels.app").fill(name);
  await formField(page, "spec.replicas").fill(String(replicas));
  created.push(name);
  const result = await pressSubmit(page, "作成");
  return resultValue(result, "resourceVersion");
}

/** API で Deployment を作成し、そのトレースの記録が終わるまで待って、トレースの ID を返す。 */
async function sendFromApi(request: APIRequestContext, name: string, replicas = 3): Promise<string> {
  await waitIdle(request);
  created.push(name);
  await submit(request, "create", deployment(name, replicas));
  return (await waitForTraceOf(request, name, "OPERATION_CREATE")).id;
}

/** 画面で送った name の作成のトレースの記録が終わるまで待ち、その ID を返す。 */
async function traceIdOf(request: APIRequestContext, name: string): Promise<string> {
  return (await waitForTraceOf(request, name, "OPERATION_CREATE")).id;
}

/** etcd のキーの、オブジェクトを見分ける部分（例: /deployments/default/web@）。 */
const deploymentKey = (name: string) => `/deployments/default/${name}@`;
const replicaSetKey = (name: string) => `/replicasets/default/${name}-`;
const podKey = (name: string) => `/pods/default/${name}-`;

/** component の kind のステップのうち、キーが fragment を含むもの。 */
const stepsAbout = (trace: TraceJson, component: string, kind: string, fragment: string) =>
  stepsOf(trace, component, kind).filter((s) => mentions(s, fragment));

/**
 * kube-apiserver の書き込み（etcd のキーと revision）ごとに、etcd での受信と保存、watch の通知、kube-apiserver での
 * watch の受信が並んでいないもの。書き込みに失敗した Txn（キーを持たない）は数えない。
 */
function writesWithoutEtcdSteps(trace: TraceJson, fragment: string): string[] {
  const writes = stepsAbout(trace, "kube-apiserver", "apiserver-etcd-write", fragment).flatMap(etcdKeyRevisions);
  const has = (component: string, kind: string, value: string) =>
    stepsOf(trace, component, kind).some((s) => etcdKeyRevisions(s).includes(value));
  return writes.filter(
    (v) =>
      !has("etcd", "etcd-receive-done", v) ||
      !has("etcd", "etcd-write", v) ||
      !has("etcd", "etcd-watch-notify", v) ||
      !has("kube-apiserver", "apiserver-watch-recv", v),
  );
}

/** ステップ id から関連付けを順に n 回たどったステップの種類。先が複数あれば最初のものをたどる。 */
function followingKinds(trace: TraceJson, id: string | undefined, n: number): (string | undefined)[] {
  const next = trace.result?.links?.find((l) => l.from === id)?.to;
  const step = trace.steps?.find((s) => s.id === next);
  return n === 0 || step === undefined ? [] : [step.kind, ...followingKinds(trace, step.id, n - 1)];
}

test("replicas: 3 の Deployment を送信する", async ({ page, request }) => {
  const errors = collectErrors(page);
  const name = testName("trace");
  await sendFromUi(page, request, name, 3);
  const id = await traceIdOf(request, name);
  const trace = await getTrace(request, id);

  const atLeast = (steps: StepJson[], n: number, what: string) =>
    expect(steps.length, `${what} のステップの数`).toBeGreaterThanOrEqual(n);
  // Deployment の POST。最初のステップで、受け取り、デコード、admission、検証、etcd への書き込みの順につながる。Kubernetes v1.28 以前は、
  // 受け取りとデコードが書き込みにつながらない（docs/experiments/0031-apiserver-request-path.md）。
  const posts = (resource: string) =>
    stepsOf(trace, "kube-apiserver", "apiserver-request").filter(
      (s) => s.extracted?.method === "POST" && s.extracted.path?.endsWith(`/${resource}`),
    );
  expect(trace.steps?.[0]?.id).toBe(posts("deployments")[0]?.id);
  expect(followingKinds(trace, posts("deployments")[0]?.id, 5)).toEqual([
    "apiserver-decode",
    "apiserver-admit",
    "apiserver-validate",
    "apiserver-admission-validate",
    "apiserver-etcd-write",
  ]);
  expect(posts("replicasets")).toHaveLength(1);
  expect(posts("pods")).toHaveLength(3);
  // Deployment: kube-apiserver から etcd への書き込み、etcd での受信と保存、watch の通知、kube-controller-manager での受信と処理。
  atLeast(stepsAbout(trace, "kube-apiserver", "apiserver-etcd-write", deploymentKey(name)), 1, "Deployment の書き込み");
  atLeast(stepsAbout(trace, "etcd", "etcd-receive", deploymentKey(name)), 1, "etcd での Deployment の受信");
  atLeast(stepsAbout(trace, "etcd", "etcd-write", deploymentKey(name)), 1, "etcd での Deployment の保存");
  atLeast(stepsAbout(trace, "etcd", "etcd-watch-notify", deploymentKey(name)), 1, "Deployment の watch の通知");
  atLeast(stepsAbout(trace, "kube-apiserver", "apiserver-watch-recv", deploymentKey(name)), 1, "Deployment の watch");
  atLeast(stepsOf(trace, "kube-controller-manager", "informer-add"), 1, "kube-controller-manager での受信");
  atLeast(stepsOf(trace, "kube-controller-manager", "controller-sync"), 1, "kube-controller-manager での処理");
  // ReplicaSet の POST と書き込み。
  expect(stepsOf(trace, "kube-controller-manager", "replicaset-create")).toHaveLength(1);
  atLeast(stepsAbout(trace, "kube-apiserver", "apiserver-etcd-write", replicaSetKey(name)), 1, "ReplicaSet の書き込み");
  // Pod の POST（3回）と、kube-scheduler での受信と binding の POST（3回）。Pod のキーへの書き込みは、作成と binding で6回以上。
  expect(stepsOf(trace, "kube-controller-manager", "pod-create")).toHaveLength(3);
  atLeast(stepsOf(trace, "kube-scheduler", "scheduler-queue-add"), 3, "kube-scheduler での受信");
  expect(stepsOf(trace, "kube-scheduler", "scheduler-binder-bind")).toHaveLength(3);
  atLeast(stepsAbout(trace, "kube-apiserver", "apiserver-etcd-write", podKey(name)), 6, "Pod と binding の書き込み");
  // ReplicaSet、Pod、binding の書き込みでも、etcd での受信と保存、watch の通知が並ぶ。
  expect(writesWithoutEtcdSteps(trace, deploymentKey(name))).toEqual([]);
  expect(writesWithoutEtcdSteps(trace, replicaSetKey(name))).toEqual([]);
  expect(writesWithoutEtcdSteps(trace, podKey(name))).toEqual([]);

  // 画面: 1つのトレースとして、これらのステップが並ぶ（関連付けられなかった処理は最後に分けて出す）。
  await page.goto(`/traces/${encodeURIComponent(id)}`);
  await expect(page.getByLabel("記録の状態")).toContainText("完了");
  const list = page.getByRole("list", { name: "ステップ", exact: true });
  const unmatched = page.getByRole("region", { name: "関連付けられなかった処理" });
  const shown = list.getByRole("listitem", { name: /^ステップ \d+$/ });
  const shownUnmatched = unmatched.getByRole("listitem", { name: /^ステップ \d+$/ });
  await expect.poll(async () => (await shown.count()) + (await shownUnmatched.count())).toBe(trace.steps?.length);
  for (const component of deploymentPathComponents) {
    await expect(list.getByRole("link", { name: component, exact: true }).first()).toBeVisible();
  }
  for (const fn of ["limitedReadBody", "OptimisticPut", "createPods", "DefaultBinder.Bind", "syncDeployment"]) {
    await expect(list).toContainText(fn);
  }
  expect(errors).toEqual([]);
});

test("Deployment を送信して、etcd での保存のステップを開く", async ({ page, request }) => {
  const errors = collectErrors(page);
  const name = testName("etcd");
  const resourceVersion = await sendFromUi(page, request, name);
  expect(resourceVersion).not.toBe("");
  const id = await traceIdOf(request, name);
  // 画面のステップの番号は、関係しない処理も含めた並びで振るので、同じ読み方で読む。
  const trace = await getTrace(request, id, true);

  // 作成した Deployment の resourceVersion と同じ revision の、etcd での保存のステップ。
  const value = (s: StepJson) =>
    etcdKeyRevisions(s).find((v) => v.endsWith(`/deployments/default/${name}@${resourceVersion}`));
  const save = stepsOf(trace, "etcd", "etcd-write").find((s) => value(s) !== undefined);
  expect(save, `revision ${resourceVersion} の etcd での保存のステップ`).toBeDefined();
  const saved = value(save as StepJson) as string;
  const write = stepsOf(trace, "kube-apiserver", "apiserver-etcd-write").find((s) =>
    etcdKeyRevisions(s).includes(saved),
  );
  expect(write, "同じキーと revision の kube-apiserver の書き込みのステップ").toBeDefined();

  await page.goto(`/traces/${encodeURIComponent(id)}/steps/${encodeURIComponent((save as StepJson).id)}`);
  await expect(page.getByLabel("ステップの概要")).toContainText("etcd");
  const links = page.getByRole("region", { name: "関連付け" });
  const fromWrite = links.getByRole("listitem", {
    name: `前のステップ ステップ ${stepNumber(trace, (write as StepJson).id)}`,
    exact: true, // 「ステップ 1」が「ステップ 12」に当たらないように
  });
  await expect(fromWrite).toContainText("kube-apiserver");
  await expect(fromWrite).toContainText("etcd-key-revision");
  // 根拠: etcd のキーと revision。revision は作成した Deployment の resourceVersion と一致する。
  const basis = fromWrite.getByRole("list", { name: "根拠" });
  await expect(basis).toContainText(`etcd のキー: ${saved.slice(0, saved.lastIndexOf("@"))}`);
  await expect(basis).toContainText(`revision: ${resourceVersion}`);
  // etcd のステップのスタックトレース、引数とローカル変数、ソースコードは、スタックと値の行のシナリオで確かめる。
  expect(errors).toEqual([]);
});

/** 全体図で見えたもの。captions は処理の現在地の表示の移り変わり、edgePassed と boxCurrent はつながりとコンポーネントが強調されたか。 */
interface PositionSeen {
  captions: string[];
  edgePassed: boolean;
  boxCurrent: boolean;
}

/** 全体図の、処理の現在地の表示と、強調したつながりの変化を集める。返す関数で、それまでに集めたものを読む。 */
async function watchPosition(page: Page): Promise<() => Promise<PositionSeen>> {
  await page.evaluate(() => {
    const seen = { captions: [] as string[], edgePassed: false, boxCurrent: false };
    (globalThis as unknown as { kaidokuSeen: typeof seen }).kaidokuSeen = seen;
    const record = () => {
      const caption = document.querySelector('[aria-label="処理の現在地"]')?.textContent ?? "";
      if (seen.captions.at(-1) !== caption) {
        seen.captions.push(caption);
      }
      if (document.querySelector(".react-flow__edge.passed") !== null) {
        seen.edgePassed = true;
      }
      if (document.querySelector('[data-position="current"]') !== null) {
        seen.boxCurrent = true;
      }
    };
    record();
    new MutationObserver(record).observe(document.body, {
      subtree: true,
      childList: true,
      characterData: true,
      attributes: true,
      attributeFilter: ["class", "data-position"],
    });
  });
  return () => page.evaluate(() => (globalThis as unknown as { kaidokuSeen: PositionSeen }).kaidokuSeen);
}

/** 処理の現在地の表示（「処理の現在地: etcd 関数」）から、コンポーネントの名前を取り出す。なしは除く。 */
function positionComponents(captions: readonly string[]): string[] {
  return captions.flatMap((c) =>
    deploymentPathComponents.filter((name) => c.startsWith(`処理の現在地: ${name}`)).slice(0, 1),
  );
}

test("送信の直後に全体図を見る", async ({ page, request }) => {
  const errors = collectErrors(page);
  const name = testName("overview");
  await waitIdle(request);
  await openOverview(page);
  const seen = await watchPosition(page);

  created.push(name);
  await submit(request, "create", deployment(name));
  await waitForTraceOf(request, name, "OPERATION_CREATE");

  // 順に強調される: 処理の現在地が4つのコンポーネントを移り、kube-scheduler は kube-controller-manager の後に来る
  // （Pod は kube-controller-manager が作ってから kube-scheduler に届く）。つながりも強調される。強調は1つを 1.8 秒
  // 残しながら通った順に進めるので（ui/src/pages/overview/useCurrentPosition.ts の defaultPacing）、記録が終わった
  // あとも、4つが出そろうまで待つ（順番待ちは最大 30 か所なので、遅れは長くても約 54 秒）。
  await expect
    .poll(async () => positionComponents((await seen()).captions), { timeout: 90_000 })
    .toEqual(expect.arrayContaining([...deploymentPathComponents]));
  const { captions, edgePassed, boxCurrent } = await seen();
  expect(boxCurrent, "処理が通っているコンポーネントが強調される").toBe(true);
  const order = positionComponents(captions);
  for (const component of deploymentPathComponents) {
    expect(order, `処理の現在地に ${component} が出る`).toContain(component);
  }
  expect(order.indexOf("kube-scheduler")).toBeGreaterThan(order.indexOf("kube-controller-manager"));
  expect(edgePassed, "処理が通ったつながりが強調される").toBe(true);
  expect(errors).toEqual([]);
});

/** 根拠のキーの種類ごとの、画面の名前（ui/src/pages/trace/stepView.ts の keyLabels）。 */
const basisLabels: Record<string, string> = {
  resourceVersion: "resourceVersion",
  "workqueue-key": "workqueue のキー",
  goroutine: "goroutine",
  "audit-id": "Audit-ID",
  uid: "UID",
};

/** 根拠のキーの、画面に出る「名前: 値」の文。etcd のキーと revision は、最後の @ で2つに分けて出る。 */
function basisTexts(kind: string, value: string): string[] {
  if (kind === "etcd-key-revision") {
    const at = value.lastIndexOf("@");
    return [`etcd のキー: ${value.slice(0, at)}`, `revision: ${value.slice(at + 1)}`];
  }
  return [`${basisLabels[kind] ?? kind}: ${value}`];
}

/** ステップのページで、関連付け link の行に、根拠の値の種類と値がすべて出ていることを確かめる。 */
async function expectLinkBasis(page: Page, trace: TraceJson, link: LinkJson): Promise<void> {
  await page.goto(`/traces/${encodeURIComponent(trace.id)}/steps/${encodeURIComponent(link.to)}`);
  const region = page.getByRole("region", { name: "関連付け" });
  const item = region
    .getByRole("listitem", { name: `前のステップ ステップ ${stepNumber(trace, link.from)}`, exact: true })
    .filter({ hasText: `（ルール ${link.rule ?? ""}）` })
    .first();
  const basis = item.getByRole("list", { name: "根拠" });
  for (const key of link.basis ?? []) {
    for (const text of basisTexts(key.kind, key.value)) {
      await expect(basis).toContainText(text);
    }
  }
  // このステップのどの関連付けにも、根拠が1つ以上出ている。
  const all = region.getByRole("listitem", { name: /^(前|次)のステップ ステップ / });
  for (const one of await all.all()) {
    await expect(one.getByRole("list", { name: "根拠" }).getByRole("listitem").first()).toBeVisible();
  }
}

test("トレースのステップどうしの関連付けを開く", async ({ page, request }) => {
  const errors = collectErrors(page);
  const name = testName("links");
  const id = await sendFromApi(request, name);
  const trace = await getTrace(request, id, true);
  const links = trace.result?.links ?? [];
  expect(links.length).toBeGreaterThan(0);

  // 根拠の種類ごとに1つずつ、関連付けを開く。Audit-ID を根拠にするルールは組み込みにないので、ここでは出ない。
  const kinds = ["etcd-key-revision", "resourceVersion", "workqueue-key", "goroutine", "uid"];
  for (const kind of kinds) {
    const link = links.find((l) => (l.basis ?? []).some((b) => b.kind === kind));
    expect(link, `根拠が ${kind} の関連付け`).toBeDefined();
    await expectLinkBasis(page, trace, link as LinkJson);
  }
  expect(errors).toEqual([]);
});

test("送信中に起きるリースの更新などの処理を確認する", async ({ page, request }) => {
  const errors = collectErrors(page);
  const name = testName("related");
  const id = await sendFromApi(request, name);
  const related = await getTrace(request, id);
  const all = await getTrace(request, id, true);
  const unrelated = all.result?.unrelated ?? [];

  // 送信のあいだにリースの更新が起きている（関係しない処理も含めて読むと、リースのキーのステップがある）。
  expect((all.steps ?? []).some((s) => mentions(s, "/leases/"))).toBe(true);
  // デフォルトの読み方（画面のデフォルトと同じ）では、リースのステップはなく、関係しない処理はすべて除かれている。
  expect((related.steps ?? []).filter((s) => mentions(s, "/leases/"))).toEqual([]);
  expect((related.steps ?? []).filter((s) => unrelated.includes(s.id))).toEqual([]);

  // 画面: 関係しない処理を隠したことと、その数が出て、並ぶステップは関係する処理だけ。
  await page.goto(`/traces/${encodeURIComponent(id)}`);
  await expect(page.getByLabel("記録の状態")).toContainText("完了");
  await expect(page.getByLabel("関係しない処理")).toContainText(
    `送信したデータに関係しない処理 ${unrelated.length} 件を隠しています。`,
  );
  const shownSteps = page.getByRole("listitem", { name: /^ステップ \d+$/ });
  await expect(shownSteps).toHaveCount(related.steps?.length ?? 0);
  await expect(page.getByLabel("関係しない", { exact: true })).toHaveCount(0);
  // 出すと、関係しない処理が薄い行で加わる。
  await page.getByRole("button", { name: "関係しない処理も出す" }).click();
  await expect(page.getByLabel("関係しない", { exact: true })).toHaveCount(unrelated.length);
  expect(errors).toEqual([]);
});

/** a と b のトレースが同じ形であること（API の応答で数え、画面の比較でも数がすべて同じと出る）。 */
async function expectSameShape(page: Page, request: APIRequestContext, a: string, b: string): Promise<void> {
  const ta = await getTrace(request, a);
  const tb = await getTrace(request, b);
  expect(shapeDiff(shapeOf(ta), shapeOf(tb)), `${a} と ${b} の形の違い`).toEqual([]);
  await page.goto(`/traces/compare?${new URLSearchParams({ a, b }).toString()}`);
  await expect(page.getByLabel("比べた結果")).toHaveText("ステップの種類ごとの数がすべて同じです。");
}

test("名前だけを変えた Deployment を5回送信する", async ({ page, request }) => {
  const errors = collectErrors(page);
  const suffix = uniqueSuffix();
  const ids: string[] = [];
  for (const i of [1, 2, 3, 4, 5]) {
    ids.push(await sendFromApi(request, `${namePrefix}same-${suffix}-${i}`, 3));
  }
  // 送信した内容で数が決まるステップ（Pod と binding の POST）が、5回とも replicas の数だけある。
  for (const id of ids) {
    expect(missingCounts(await getTrace(request, id), 3), `${id} の数の足りないステップ`).toEqual([]);
  }
  // 1回目と、2回目から5回目のそれぞれが同じ形。
  const [first, ...rest] = ids;
  for (const id of rest) {
    await expectSameShape(page, request, first as string, id);
  }
  expect(errors).toEqual([]);
});

test("kubectl apply で Deployment を送信する", async ({ page, request }) => {
  const errors = collectErrors(page);
  const suffix = uniqueSuffix();
  const fromUi = `${namePrefix}ui-${suffix}`;
  const fromKubectl = `${namePrefix}apply-${suffix}`;
  await sendFromUi(page, request, fromUi, 3);
  const uiTrace = await traceIdOf(request, fromUi);

  // kubectl は送信を待たない記録（StartRecording）に入れる。記録を始めてから kubectl apply で送る。
  await waitIdle(request);
  const { traceId } = await call<{ traceId?: string }>(request, rpc("TraceService", "StartRecording"));
  expect(traceId).toBeTruthy();
  created.push(fromKubectl);
  kubectl(["apply", "-f", "-"], deployment(fromKubectl, 3));
  const applied = await waitFinished(request, traceId as string);
  expect(missingCounts(applied, 3)).toEqual([]);

  // 画面: kubectl で送ったトレースも表示され、UI から送ったトレースと同じ形になる。
  // 送信を待たない記録は送信したオブジェクトが分からないので、関係しない処理を絞らない（usecase/relevance.go の narrow）。
  // そのためリースの更新などが入って数が違うと出るなら、それがこの行の未実装の部分。
  await page.goto(`/traces/${encodeURIComponent(traceId as string)}`);
  await expect(page.getByLabel("記録の状態")).toContainText("完了");
  await expect(page.getByRole("list", { name: "ステップ", exact: true }).getByRole("listitem").first()).toBeVisible();
  await expectSameShape(page, request, uiTrace, traceId as string);
  expect(errors).toEqual([]);
});

test("replicas だけを変えた Deployment を2回送信し、2つのトレースを比較する", async ({ page, request }) => {
  const errors = collectErrors(page);
  const suffix = uniqueSuffix();
  // 同じ名前では2回目が更新になり、別の処理になるので、名前の末尾だけを変えた2つを作る（比べるのは種類ごとの数で、名前は比べない）。
  const two = `${namePrefix}cmp-${suffix}-a`;
  const three = `${namePrefix}cmp-${suffix}-b`;
  await sendFromApi(request, two, 2);
  await sendFromApi(request, three, 3);

  // トレースの一覧で2つを選び、比較を開く。
  await page.goto("/traces?kind=Deployment");
  for (const name of [two, three]) {
    await page.getByRole("checkbox", { name: new RegExp(`^比べる: apps/v1 Deployment default/${name} `) }).check();
  }
  await page.getByRole("link", { name: "選んだ2つを比較する" }).click();
  await expect(page.getByRole("heading", { name: "トレースの比較" })).toBeVisible();

  // 2つのトレースが並んで表示される。
  const headers = page.getByRole("table", { name: "比べたトレース" });
  await expect(headers).toContainText(`default/${two}`);
  await expect(headers).toContainText(`default/${three}`);
  // 違いのあるステップが分かる: Pod の POST は2回と3回で、数が違うと出る。
  await expect(page.getByLabel("比べた結果")).toContainText("数が違うステップの種類が");
  const podRow = page
    .getByRole("table", { name: "ステップの種類ごとの数" })
    .getByRole("row")
    .filter({ hasText: "kube-controller-manager" })
    .filter({ hasText: "pod-create" });
  await expect(podRow).toContainText("数が違う");
  const differing = page.getByRole("region", { name: "違うステップ" });
  await expect(differing.getByRole("table", { name: "kube-controller-manager pod-create" })).toBeVisible();
  expect(errors).toEqual([]);
});
