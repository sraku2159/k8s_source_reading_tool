// 要件の「クラスタの起動と設定の受入条件」を、本物の kaidoku-dev を相手に行ごとに試す（docs/requirements.md）。
// クラスタは1つなので、停止やビルドし直しをした行は、終わったら動いている状態とデフォルトの設定値に戻す。
// 「データを初期化」は作成済みのオブジェクトをすべて消すので、その行は erase/ に分けた（指定したときだけ動く）。
import { expect, test, type Page } from "@playwright/test";
import { submit, waitForTrace } from "./support/api";
import { ensureClusterRunning, waitRunning } from "./support/cluster";
import {
  expectFlagsListed,
  expectPageFitsScreen,
  callWhenIdle,
  clickClusterButton,
  currentSettings,
  definitionOf,
  execInBox,
  flagLoadedCell,
  flagRow,
  gateLoadedCell,
  gateRow,
  getSettings,
  listSources,
  openSettings,
  rebuildOnPage,
  rebuildTimeoutMs,
  restoreSettings,
  runningBoxes,
  sameSettings,
  sampleStates,
  statesOf,
  buildBox,
  waitAllState,
  type FeatureGateSetting,
  type SettingsResponse,
} from "./support/component";
import { components, startTimeoutMs } from "./support/env";
import { cleanupKubeconfig, kubectl } from "./support/kubectl";
import { deployment } from "./support/manifests";
import { collectErrors, componentState, openOverview, testName } from "./support/page";
import { rpc } from "./support/rpc";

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

/**
 * etcd の実行のログに新しい行が足されるまで待つ時間。etcd は、kube-apiserver が5分ごとに頼む compaction のたびにログを出す。ただし
 * kube-apiserver が起動してから最初の compaction までは10分かかる（5分後の1回目は、etcd に残っている前の回の番号を読むだけで
 * 終わる。k8s.io/apiserver の storage/etcd3/compact.go）。すぐ前のシナリオが kube-apiserver をビルドし直すので、10分より長く待つ。
 */
const newLogTimeoutMs = Number(process.env.KAIDOKU_NEW_LOG_TIMEOUT_MS ?? 12 * 60_000);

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
  test.setTimeout(3 * startTimeoutMs);
  const errors = collectErrors(page);
  // 動いているクラスタでは起動ボタンを押しても何も変わらないので、先に止めてから押す（データは残る）。
  await callWhenIdle(request, rpc("ClusterService", "StopCluster"));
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

// 受入条件の「設定で参照先を別のリポジトリ、ブランチ、タグ、コミットに変えて起動する」は 20-versions.scenario.ts が確かめる。

test("kube-controller-manager の詳細ページで設定値を1つ変え、ビルドボタンを押す", async ({ page, request }) => {
  test.setTimeout(3 * rebuildTimeoutMs);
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
  test.setTimeout(3 * rebuildTimeoutMs);
  const errors = collectErrors(page);
  const name = testName("keep");
  try {
    const created = await submit(request, "create", deployment(name, 1));
    // 記録の途中で kube-apiserver を止めないよう、記録が終わるのを待つ。
    await waitForTrace(request, name);
    expect(deploymentUid(name)).toBe(created.uid);
    const region = await openSettings(page, "kube-apiserver");
    await expect(region.getByLabel("変えた値")).toContainText("最後のビルドの指定から変えた値はありません。");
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

// 受入条件の「手元のソースコードにログを出す行を1行追加し、ビルドし直す」は 20-versions.scenario.ts が確かめる。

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

// 受入条件の「Kubernetes の参照先を v1.36.0 から v1.37.0 に変えて起動する」と「etcd の参照先の決め方を「指定」にし、別のタグを書いて
// 起動する」は、etcd のデータを前のバージョンで開けなくなることがあるので erase/02-versions.scenario.ts が、「手元の etcd の
// ソースコードにログを出す行を1行追加し、etcd をビルドし直す」は 20-versions.scenario.ts が確かめる。

test("任意のコンポーネントの設定値の一覧を開く", async ({ page, request }) => {
  const errors = collectErrors(page);
  await expectFlagsListed(page, request);
  expect(errors).toEqual([]);
});

test("kube-apiserver の詳細ページで feature gate の一覧を開く", async ({ page, request }) => {
  test.setTimeout(3 * rebuildTimeoutMs);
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
  test.setTimeout(newLogTimeoutMs + 5 * 60_000);
  const errors = collectErrors(page);
  // etcd を使う。kube-apiserver が頼む compaction のたびに実行のログを出すので、newLogTimeoutMs まで待てば行が増える。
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
  await expect
    .poll(() => last.textContent(), {
      timeout: newLogTimeoutMs,
      intervals: [5_000],
      message:
        "etcd の実行のログに新しい行が足されない。kube-apiserver のログの最後の「$ 」の行（起動した時刻）から10分たっていれば、" +
        "画面を開き直して行が増えるかを見る（増えればログの流れが、増えなければ compaction が止まっている）",
    })
    .not.toBe(first);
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

// 受入条件の「作ったコンテナと保存したデータを削除し、同じ定義から作り直す」（kaidoku-dev down と up）は、UI と API を出している
// バックエンドのコンテナごと消すので、ここからは回せない。手で確かめる手順は README.md の「手で確かめる行」に書いた。

test("[39] クラスタが動いているあいだは、データを初期化する前の確認で消せない", async ({ page }) => {
  const errors = collectErrors(page);
  await openOverview(page);
  await page
    .getByRole("region", { name: "クラスタの操作" })
    .getByRole("button", { name: "データを初期化", exact: true })
    .click();
  const dialog = page.getByRole("dialog", { name: "データを初期化する前の確認" });
  await expect(dialog).toContainText("クラスタが動いているので、まだ消せません");
  // 動いているコンポーネントの名前を出す。消すボタンは押せない。
  for (const c of components) {
    await expect(dialog).toContainText(c);
  }
  await expect(dialog.getByRole("button", { name: "データを消す" })).toBeDisabled();
  await dialog.getByRole("button", { name: "消さない" }).click();
  await expect(dialog).toBeHidden();
  expect(errors).toEqual([]);
});
