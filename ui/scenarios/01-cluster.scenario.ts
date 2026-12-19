// 要件の「クラスタの起動と設定の受入条件」を、本物の kaidoku-dev を相手に行ごとに試す（docs/requirements.md）。
// クラスタは1つなので、停止やビルドし直しをした行は、終わったら動いている状態とデフォルトの設定値に戻す。
// 「データを初期化」は確認なしで作成済みのオブジェクトを消すので、その行はこのファイルの最後に置く。
import { expect, test, type Page } from "@playwright/test";
import { submit, waitForTrace } from "./support/api";
import { ensureClusterRunning, waitRunning } from "./support/cluster";
import {
  expectPageFitsScreen,
  callWhenIdle,
  clickClusterButton,
  currentSettings,
  definitionOf,
  describedInHelp,
  execInBox,
  flagLoadedCell,
  flagRow,
  gateLoadedCell,
  gateRow,
  getSettings,
  helpOutput,
  listSources,
  openSettings,
  rebuildOnPage,
  restoreSettings,
  runningBoxes,
  sameSettings,
  sampleStates,
  squash,
  statesOf,
  buildBox,
  waitAllState,
  type FeatureGateSetting,
  type SettingsResponse,
} from "./support/component";
import { components, startTimeoutMs } from "./support/env";
import { cleanupKubeconfig, kubectl } from "./support/kubectl";
import { deployment } from "./support/manifests";
import { collectErrors, componentState, openOverview, uniqueSuffix } from "./support/page";

/** kube-apiserver をビルドし直したあと、リーダーを失って終わるコンポーネントがないか見続ける長さ。 */
const leaderLossWindowMs = 15_000;

/** 設定値を変えてビルドし直す行で変える kube-controller-manager の設定値（変えてもほかの行に響かないもの）。 */
const controllerFlag = "concurrent-deployment-syncs";

/**
 * feature gate を変えてビルドし直す行で切り替える kube-apiserver の feature gate の候補。前から順に、参照先に
 * あってデフォルト値に固定されていないものを使う。どれも切り替えても API の振る舞いがほとんど変わらない
 * （/flagz と /statusz を足す、壊れたオブジェクトを消す指定を許す）。
 */
const gateCandidates = ["ComponentFlagz", "ComponentStatusz", "AllowUnsafeMalformedObjectDeletion"];

/** 実行のログに新しい行が足されるまで待つ時間。etcd は kube-apiserver の5分ごとの compaction でログを出す。 */
const newLogTimeoutMs = Number(process.env.KAIDOKU_NEW_LOG_TIMEOUT_MS ?? 8 * 60_000);

test.beforeEach(async ({ request }) => {
  await ensureClusterRunning(request);
});

test.afterAll(() => {
  cleanupKubeconfig();
});

/** 有効かどうかの表示名（画面の enabledLabel と同じ）。 */
const enabledLabel = (enabled: boolean) => (enabled ? "有効" : "無効");

/** 設定値と feature gate を、どれも指定していない（デフォルト値で動く）か。 */
function isDefault(res: SettingsResponse): boolean {
  return sameSettings(currentSettings(res), { flags: {}, featureGates: {} });
}

/** kubectl で default の Deployment の uid を読む。なければ空。 */
function deploymentUid(name: string): string {
  try {
    return kubectl(["get", "deployment", name, "-n", "default", "-o", "jsonpath={.metadata.uid}"]).trim();
  } catch {
    return "";
  }
}

/** kubectl で default の Deployment を消す（なくてもよい）。 */
function deleteDeployment(name: string): void {
  kubectl(["delete", "deployment", name, "-n", "default", "--ignore-not-found", "--wait=false"]);
}

/** 設定値の一覧の表を、行ごとに名前、値、デフォルト値、説明にして読む。 */
async function readFlagTable(page: Page) {
  return page
    .getByRole("region", { name: "設定値" })
    .locator("tbody tr:has(input)")
    .evaluateAll((rows) =>
      rows.map((tr) => {
        const cells = tr.querySelectorAll("td");
        return {
          name: (tr.querySelector("th code")?.textContent ?? "").replace(/^--/, ""),
          value: tr.querySelector("input")?.value ?? "",
          default: cells[1]?.textContent ?? "",
          description: cells[3]?.textContent ?? "",
        };
      }),
    );
}

/** feature gate の一覧の表を、行ごとに名前、有効か、デフォルト値、ステージにして読む。 */
async function readGateTable(page: Page) {
  return page
    .getByRole("region", { name: "feature gate" })
    .locator("tbody tr")
    .evaluateAll((rows) =>
      rows.map((tr) => {
        const cells = tr.querySelectorAll("td");
        return {
          name: tr.querySelector("th")?.textContent ?? "",
          checked: tr.querySelector("input")?.checked ?? false,
          default: cells[1]?.textContent ?? "",
          stage: cells[2]?.textContent ?? "",
        };
      }),
    );
}

/** 切り替える feature gate を候補から選ぶ。 */
function pickGate(gates: readonly FeatureGateSetting[]): FeatureGateSetting {
  const gate = gateCandidates
    .map((name) => gates.find((g) => g.name === name))
    .find((g) => g !== undefined && !g.lockToDefault);
  expect(
    gate,
    `kube-apiserver に切り替えられる候補の feature gate がない（${gateCandidates.join(", ")}）`,
  ).toBeDefined();
  return gate as FeatureGateSetting;
}

test("UI でクラスタの起動ボタンを押す", async ({ page, request }) => {
  const errors = collectErrors(page);
  // 動いているクラスタでは起動ボタンを押しても何も変わらないので、先に止めてから押す（データは残る）。
  await callWhenIdle(request, "StopCluster");
  await waitAllState(request, "stopped");
  await openOverview(page);
  for (const name of components) {
    await expect(componentState(page, name)).toHaveText("停止");
  }
  await clickClusterButton(page, "クラスタを起動");
  for (const name of components) {
    await expect(componentState(page, name)).toHaveText("起動中", { timeout: startTimeoutMs });
  }
  expect(kubectl(["get", "--raw", "/readyz"]).trim()).toBe("ok");
  // デフォルトの設定: どのコンポーネントも、設定値と feature gate を何も指定していない。
  for (const name of components) {
    expect(isDefault(await getSettings(request, name)), `${name} の設定値の指定`).toBe(true);
  }
  expect(errors).toEqual([]);
});

// 画面に参照先を指定する入力項目がない（ClusterControls は pins を渡さず、定義のデフォルトで起動する。Issue はまだない）。
// 手で確かめる手順: クラスタを止めてから、API に参照先を渡して起動する。
//   curl -s -X POST http://127.0.0.1:8080/api/kaidoku.ui.v1.ClusterService/StartCluster -H 'Content-Type: application/json' \
//     -d '{"pins":{"kubernetes":{"location":"https://github.com/kubernetes/kubernetes","ref":"<ブランチ、タグ、コミット>"}}}'
// 4つが「起動中」になったら、各コンポーネントの「参照先」のページで、参照先とコミットが指定したものになっていることを見る。
// 別のリポジトリ（fork）でも同じことを確かめ、最後に pins なしで起動し直してデフォルトに戻す。
test.fixme("設定で参照先を別のリポジトリ、ブランチ、タグ、コミットに変えて起動する", () => {});

test("kube-controller-manager の詳細ページで設定値を1つ変え、ビルドボタンを押す", async ({ page, request }) => {
  const errors = collectErrors(page);
  const component = "kube-controller-manager";
  const before = await getSettings(request, component);
  const flag = before.flags.find((f) => f.name === controllerFlag);
  expect(flag, `${component} に --${controllerFlag} がない`).toBeDefined();
  const next = String(Number(flag?.value ?? flag?.default ?? "5") + 1);
  const others = components.filter((c) => c !== component);
  try {
    const region = await openSettings(page, component);
    await page.getByLabel(`--${controllerFlag} の値`, { exact: true }).fill(next);
    await expect(region.getByLabel("変えた値")).toContainText("1 件の値を変えています。");
    const sampler = sampleStates(request);
    await rebuildOnPage(region);
    const samples = await sampler.stop();
    // kube-controller-manager だけがビルドし直された（ビルド中を通った）。
    expect([...statesOf(samples, component)]).toContain("building");
    // ほかのコンポーネントは、ビルドし直しのあいだずっと動いていて、状態が一度も変わっていない。
    for (const o of others) {
      expect([...statesOf(samples, o)], `${o} の状態`).toEqual(["running"]);
    }
    // 起動時に読み込んだ値として、変更後の値が出る（指定と違うという断りは出ない）。
    const row = flagRow(page, controllerFlag);
    await expect(flagLoadedCell(row)).toHaveText(next);
    expect((await getSettings(request, component)).flags.find((f) => f.name === controllerFlag)?.loaded).toBe(next);
    expect(errors).toEqual([]);
  } finally {
    await restoreSettings(request, component, currentSettings(before));
  }
});

test("Deployment を作成したあと、kube-apiserver をビルドし直す", async ({ page, request }) => {
  const errors = collectErrors(page);
  const name = `scenario-keep-${uniqueSuffix()}`;
  const created = await submit(request, "create", deployment(name, 1));
  // 記録の途中で kube-apiserver を止めないよう、記録が終わるのを待つ。
  await waitForTrace(request, name);
  expect(deploymentUid(name)).toBe(created.uid);
  try {
    const region = await openSettings(page, "kube-apiserver");
    await expect(region.getByLabel("変えた値")).toContainText("値は変えていません。");
    await rebuildOnPage(region);
    // kube-apiserver が止まっているあいだに、kube-controller-manager と kube-scheduler がリースを更新できずに
    // 終わることがある（renew deadline は10秒）。終わっても、クラスタを起動し直さずに、自動で起動し直されて
    // 戻るのを待つ（#619）。終わるのはビルドし直しが終わるころなので、その分だけ見続けてから待つ。
    const sampler = sampleStates(request);
    await new Promise((r) => setTimeout(r, leaderLossWindowMs));
    await waitRunning(request);
    const samples = await sampler.stop();
    // クラスタを起動し直していないので、ビルドし直しのあと kube-apiserver は一度も止まっていない。
    expect([...statesOf(samples, "kube-apiserver")]).toEqual(["running"]);
    // ビルドし直したあとも、同じオブジェクト（uid が同じ）が残っている。
    expect(deploymentUid(name)).toBe(created.uid);
    expect(errors).toEqual([]);
  } finally {
    deleteDeployment(name);
  }
});

// Mac の手元のソースコードを書き換える手順で、ここ（Playwright）からは書き換えられない。また、手元の作業ツリーを
// 参照先にする入力項目が画面にない（pins の workingTree、Issue はまだない）。
// 手で確かめる手順: 手元の kubernetes の作業ツリー（例: pkg/controller/deployment/deployment_controller.go の
// syncDeployment の先頭）に klog.InfoS("kaidoku scenario") を1行足す。working_tree を指定して起動し
// （{"pins":{"kubernetes":{"location":"<作業ツリーの絶対パス>","workingTree":true}}}）、kube-controller-manager の
// 詳細ページで「ビルドし直す」を押す。Deployment を1つ送り、「ログ」の実行のログに kaidoku scenario が出ることを見る。
test.fixme("手元のソースコードにログを出す行を1行追加し、ビルドし直す", () => {});

test("etcd の参照先の決め方をデフォルトのままにしてクラスタを起動する", async ({ page, request }) => {
  const errors = collectErrors(page);
  const source = (await listSources(request)).get("etcd");
  const dep = source?.dependency;
  const version = dep?.version?.version ?? "";
  expect(source?.rule, "etcd の決め方").toBe("followed");
  expect(dep?.version?.file).toBe("build/dependencies.yaml");
  expect(version).not.toBe("");
  await page.goto("/components/etcd/source");
  await expect(page.getByLabel("状態", { exact: true })).toHaveText("起動中");
  const region = page.getByRole("region", { name: "参照先" });
  await expect(definitionOf(region, "決め方")).toHaveText("依存に従う");
  // 依存の情報のバージョンに v を付けたタグを、etcd のリポジトリから取り出してビルドしている。
  await expect(definitionOf(region, "参照先")).toHaveText(`https://github.com/etcd-io/etcd v${version}`);
  await expect(definitionOf(region, "コミット")).not.toBeEmpty();
  // 根拠: Kubernetes の参照先の build/dependencies.yaml にある etcd のバージョン。
  const evidence = page.getByLabel("根拠", { exact: true });
  await expect(evidence).toContainText(`${dep?.from} の build/dependencies.yaml:${dep?.version?.line}`);
  await expect(evidence).toContainText(`etcd のバージョン ${version}`);
  await expect(page.getByLabel("依存の情報との違い")).toHaveCount(0);
  expect(errors).toEqual([]);
});

// 参照先を v1.37.0 に変える入力項目が画面になく、v1.37.0 のソースの取得と4つのビルドに長くかかるため、手で確かめる。
// 手で確かめる手順: クラスタを止め、{"pins":{"kubernetes":{"location":"https://github.com/kubernetes/kubernetes","ref":"v1.37.0"}}}
// で起動する（上の curl と同じ）。etcd の「参照先」のページで、参照先が v1.37.0 の build/dependencies.yaml の etcd のバージョンに
// なり、根拠のコミットが v1.37.0 のものになることを見る。etcd のバージョンが v1.36.0 と同じなら、「ビルドのログ」に
// use the last successful build が出て（reuse-build）、違うときだけ build の行が出ることを見る。最後に pins なしで起動し直す。
test.fixme("etcd の参照先の決め方をデフォルトのままにして、Kubernetes の参照先を v1.36.0 から v1.37.0 に変えて起動する", () => {});

// 画面に参照先を指定する入力項目がない（pins、Issue はまだない）。etcd のバージョンを変えると、残っているデータを古いバージョンで読めない
// こともあるので、自動では回さない。
// 手で確かめる手順: クラスタを止め、{"pins":{"etcd":{"location":"https://github.com/etcd-io/etcd","ref":"<別のタグ（例: v3.6.7）>"}}}
// で起動する。etcd の「参照先」のページで、決め方が「指定」、参照先が指定したタグになり、「依存の情報では … ですが、
// … を使っています。」の断りが出ることを見る。最後に pins なしで起動し直す。
test.fixme("etcd の参照先の決め方を「指定」にし、別のタグを書いて起動する", () => {});

// Mac の手元の etcd のソースコードを書き換える手順で、ここからは書き換えられない（作業ツリーを指定する入力項目もない）。
// 手で確かめる手順: 手元の etcd の作業ツリーの server/etcdmain/etcd.go の startEtcdOrProxyV2 の先頭に
// lg.Info("kaidoku scenario") を1行足し、{"pins":{"etcd":{"location":"<作業ツリーの絶対パス>","workingTree":true}}} で起動する。
// etcd の詳細ページで「ビルドし直す」を押し、「ログ」の実行のログに kaidoku scenario が出ることを見る。
test.fixme("手元の etcd のソースコードにログを出す行を1行追加し、etcd をビルドし直す", () => {});

test("任意のコンポーネントの設定値の一覧を開く", async ({ page, request }) => {
  const errors = collectErrors(page);
  const sources = await listSources(request);
  for (const component of components) {
    const res = await getSettings(request, component);
    expect(res.flags.length, `${component} の設定値の数`).toBeGreaterThan(0);
    await openSettings(page, component);
    await expectPageFitsScreen(page, `${component} の設定値`);
    const rows = await readFlagTable(page);
    // すべての設定値が、値（指定した値か空）、デフォルト値、説明とともに出ている。
    expect(rows.map((r) => r.name)).toEqual(res.flags.map((f) => f.name));
    const shownWrong = res.flags.filter((f, i) => {
      const r = rows[i];
      return (
        r.value !== (f.value ?? "") ||
        r.default !== (f.default ?? "") ||
        squash(r.description) !== squash(f.description ?? "") ||
        squash(r.description) === ""
      );
    });
    expect(
      shownWrong.map((f) => f.name),
      `${component} の値、デフォルト値、説明が API と違うか空の行`,
    ).toEqual([]);
    // 説明は、参照先からビルドしたバイナリの --help の説明文と一致する。
    const help = helpOutput(component, sources.get(component)?.build?.dir ?? "");
    const notInHelp = res.flags.filter((f) => !describedInHelp(help, f.description ?? "")).map((f) => f.name);
    expect(notInHelp, `${component} の --help にない説明`).toEqual([]);
  }
  expect(errors).toEqual([]);
});

// v1.37.0 のソースの取得と4つのビルドに長くかかり、参照先を変える入力項目も画面にないため、手で確かめる。
// 手で確かめる手順: 上の v1.37.0 の行と同じく起動し、この「任意のコンポーネントの設定値の一覧を開く」の行を
// そのまま回す（説明を、その参照先からビルドしたバイナリの --help と比べている）。最後に pins なしで起動し直す。
test.fixme("Kubernetes の参照先を v1.36.0 から v1.37.0 に変えて起動し、設定値の一覧を開く", () => {});

test("kube-apiserver の詳細ページで feature gate の一覧を開く", async ({ page, request }) => {
  const errors = collectErrors(page);
  const component = "kube-apiserver";
  const before = await getSettings(request, component);
  expect(before.featureGates.length).toBeGreaterThan(0);
  await openSettings(page, component, "feature-gates");
  await expectPageFitsScreen(page, `${component} の feature gate`);
  // 各 feature gate の有効かどうか、参照先でのデフォルト値、ステージが出ている。
  const rows = await readGateTable(page);
  expect(rows.map((r) => r.name)).toEqual(before.featureGates.map((g) => g.name));
  const shownWrong = before.featureGates.filter((g, i) => {
    const r = rows[i];
    return (
      r.checked !== (g.enabled ?? g.default ?? false) ||
      r.default !== enabledLabel(g.default ?? false) ||
      r.stage !== (g.stage ?? "") ||
      r.stage === ""
    );
  });
  expect(
    shownWrong.map((g) => g.name),
    "有効かどうか、デフォルト値、ステージが API と違うか空の行",
  ).toEqual([]);

  // 値を変えてビルドし直すと、変更した値で起動する。
  const gate = pickGate(before.featureGates);
  const next = !(gate.enabled ?? gate.default ?? false);
  try {
    const region = await openSettings(page, component, "feature-gates");
    await page.getByLabel(`${gate.name} を有効にする`, { exact: true }).setChecked(next);
    await expect(region.getByLabel("変えた値")).toContainText("1 件の値を変えています。");
    await rebuildOnPage(region);
    await expect(gateLoadedCell(gateRow(page, gate.name))).toHaveText(enabledLabel(next));
    expect((await getSettings(request, component)).featureGates.find((g) => g.name === gate.name)?.loaded).toBe(next);
    expect(errors).toEqual([]);
  } finally {
    await restoreSettings(request, component, currentSettings(before));
  }
});

test("コンポーネントの詳細ページでログを開く", async ({ page }) => {
  const errors = collectErrors(page);
  // etcd を使う。kube-apiserver が5分ごとに compaction を頼み、etcd はそのたびに実行のログを出すので、待てば必ず行が増える。
  await page.goto("/components/etcd/logs?kind=build");
  const lines = page.getByRole("list", { name: "ログの行" });
  await expect(lines.getByRole("listitem").first()).toBeVisible();

  await page.getByRole("navigation", { name: "ログの種類" }).getByRole("link", { name: "実行のログ" }).click();
  await expect(page).toHaveURL(/\/components\/etcd\/logs$/);
  await expect(lines.getByRole("listitem").first()).toBeVisible();
  // 開いたまま、新しい行が下に足される（開き直さずに、最後の行が変わる）。
  await expectPageFitsScreen(page, "etcd の実行のログ");
  const last = lines.getByRole("listitem").last();
  const first = await last.textContent();
  await expect.poll(() => last.textContent(), { timeout: newLogTimeoutMs, intervals: [5_000] }).not.toBe(first);
  expect(errors).toEqual([]);
});

test("実行環境にコンテナを選び、クラスタを起動する", async ({ page, request }) => {
  // コンテナを選ぶのは kaidoku-dev up（デフォルトの実行環境が container）で、シナリオを回す前に済んでいる。
  // ここでは、その結果としてコンポーネントごとのコンテナがあり、ツールとソースがそろってクラスタが動いていることを見る。
  const errors = collectErrors(page);
  const boxes = runningBoxes();
  for (const name of components) {
    expect(
      boxes.some((b) => new RegExp(`^kaidoku-${name}-\\d+$`).test(b)),
      `${name} のコンテナ（${boxes.join(", ")}）`,
    ).toBe(true);
  }
  expect(boxes).toEqual(expect.arrayContaining([buildBox, "kaidoku-backend"]));
  // ソースコードの取得: 各コンポーネントのソースにコミットがある。ツールの導入: その Go を mise で動かせる。
  const sources = await listSources(request);
  for (const name of components) {
    const build = sources.get(name)?.build;
    expect(build?.resolved?.commit, `${name} のコミット`).toBeTruthy();
    expect(build?.goVersion, `${name} の Go のバージョン`).toBeTruthy();
    const go = execInBox(buildBox, ["mise", "exec", `go@${build?.goVersion}`, "--", "go", "version"]);
    expect(go).toContain(`go${build?.goVersion}`);
  }
  await openOverview(page);
  for (const name of components) {
    await expect(componentState(page, name)).toHaveText("起動中");
  }
  expect(errors).toEqual([]);
});

// kaidoku-dev down と up は Mac の CLI の操作で、UI と API を出しているバックエンドのコンテナごと消すので、ここからは回せない。
// 手で確かめる手順: experiments/mac-up/README.md の手順（down でコンテナとデータの置き場を消す、同じ定義で up し直す）を通し、
// コンテナの一覧が前と同じ6つ（コンポーネント4つ、kaidoku-build、kaidoku-backend）になり、UI の「クラスタを起動」で
// 4つが「起動中」になることを見る。そのあと、このシナリオをもう一度回す。
test.fixme("作ったコンテナと保存したデータを削除し、同じ定義から作り直す", () => {});

// 偽の実装のテストは Go のテストで確かめる（本物のクラスタは使わない）。
// 手で確かめる手順: リポジトリの直下で go test ./internal/core/usecase/... ./internal/core/contract/... ./cmd/kaidoku-dev/... を回し、
// 環境の用意（Provisioner）とクラスタの起動（Cluster.Start）のテストが通ることを見る。
test.fixme("実行環境を偽の実装に差し替えて、テストを動かす", () => {});

// データを初期化すると、ほかのシナリオが作ったオブジェクトも確認なしで消えるので、このファイルの最後に置く。
test("クラスタを停止し、etcd のデータを初期化してから起動する", async ({ page, request }) => {
  const errors = collectErrors(page);
  const name = `scenario-reset-${uniqueSuffix()}`;
  await submit(request, "create", deployment(name, 1));
  await waitForTrace(request, name);
  expect(deploymentUid(name)).not.toBe("");

  await openOverview(page);
  await clickClusterButton(page, "クラスタを停止");
  for (const c of components) {
    await expect(componentState(page, c)).toHaveText("停止", { timeout: startTimeoutMs });
  }
  await clickClusterButton(page, "データを初期化");
  // 初期化は裏で進む。終わるまでは起動を受け付けないので、起動のボタンは受け付けられるまで押し直す。
  await clickClusterButton(page, "クラスタを起動");
  await expect(page.getByLabel("手順の失敗")).toHaveCount(0);
  for (const c of components) {
    await expect(componentState(page, c)).toHaveText("起動中", { timeout: startTimeoutMs });
  }
  // 作成済みのオブジェクトが消えた、空の状態で起動している。
  expect(deploymentUid(name)).toBe("");
  expect(kubectl(["get", "deployments", "-n", "default", "-o", "name"]).trim()).toBe("");
  expect(errors).toEqual([]);
});
