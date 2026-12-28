// 要件の「クラスタの状態の俯瞰の受入条件」を、本物の kaidoku-dev を相手に行ごとに試す（docs/requirements.md）。
// クラスタは1つなので、停止やビルドし直しをした行は、終わったら動いている状態に戻す。
import { expect, test, type Page } from "@playwright/test";
import { ensureClusterRunning } from "./support/cluster";
import {
  callWhenIdle,
  clickClusterButton,
  currentSettings,
  getSettings,
  rebuildOnPage,
  rebuildTimeoutMs,
  sampleStates,
  settingsRegion,
  showAllSettings,
  statesOf,
  type StateSample,
} from "./support/component";
import { signalComponent } from "./support/detail";
import { components, startTimeoutMs } from "./support/env";
import { collectErrors, componentState, openOverview } from "./support/page";
import { rpc } from "./support/rpc";

/** リアルタイム（処理が起きてから画面に出るまで）の上限。 */
const realtimeMs = 1_000;

/** 全体図の状態の遅れを測る基準にする、API で状態を取る間隔。遅れはこの分だけ大きく測れることがある。 */
const sampleIntervalMs = 200;

/** 状態の表示名（画面の cluster/componentState.ts と同じ）。 */
const stateLabels: Record<string, string> = {
  stopped: "停止",
  building: "ビルド中",
  initializing: "初期化中",
  running: "起動中",
  "shutting-down": "シャットダウン中",
  failed: "失敗",
};

/** 全体図の状態の表示が変わった記録の1つ。at はブラウザの Date.now（テストと同じ機械の時計）。 */
interface ShownState {
  component: string;
  label: string;
  at: number;
}

test.beforeEach(async ({ request }) => {
  await ensureClusterRunning(request);
});

/** 全体図の各コンポーネントの状態の表示が変わるたびに、その文字と時刻をページの中に記録し始める。 */
async function recordShownStates(page: Page): Promise<void> {
  await page.evaluate(
    (names) => {
      const log: { component: string; label: string; at: number }[] = [];
      const last = new Map<string, string>();
      const read = () => {
        for (const n of names) {
          const text = document.querySelector(`[aria-label="${n} の状態"]`)?.textContent ?? "";
          if (text !== "" && last.get(n) !== text) {
            last.set(n, text);
            log.push({ component: n, label: text, at: Date.now() });
          }
        }
      };
      read();
      new MutationObserver(read).observe(document.body, { subtree: true, childList: true, characterData: true });
      (window as unknown as { kaidokuShownStates: typeof log }).kaidokuShownStates = log;
    },
    components as readonly string[],
  );
}

/** recordShownStates で記録した表示の変化。 */
function shownStates(page: Page): Promise<ShownState[]> {
  return page.evaluate(() => (window as unknown as { kaidokuShownStates: ShownState[] }).kaidokuShownStates);
}

/** API の記録で、component が初めて state になった時刻。なければ undefined。 */
function firstSeen(samples: readonly StateSample[], component: string, state: string): number | undefined {
  return samples.find((s) => s.states.some((c) => c.component === component && c.state === state))?.at;
}

/** API の記録で、component が最後に state になった（その前は state でなかった）時刻。なければ undefined。 */
function lastEntered(samples: readonly StateSample[], component: string, state: string): number | undefined {
  let at: number | undefined;
  let before = "";
  for (const s of samples) {
    const now = s.states.find((c) => c.component === component)?.state ?? "";
    if (now === state && before !== state) {
      at = s.at;
    }
    before = now;
  }
  return at;
}

/** 全体図の記録で、component の表示が label になった最初か最後の時刻。 */
function shownAt(shown: readonly ShownState[], component: string, label: string, which: "first" | "last") {
  const hits = shown.filter((s) => s.component === component && s.label === label);
  return (which === "first" ? hits[0] : hits.at(-1))?.at;
}

test("クラスタの起動からビルドし直しまでを全体図で見る", async ({ page, request }) => {
  test.setTimeout(3 * startTimeoutMs);
  const errors = collectErrors(page);
  const target = "kube-scheduler";
  await openOverview(page);
  for (const name of components) {
    await expect(componentState(page, name)).toHaveText("起動中");
  }
  await recordShownStates(page);
  const sampler = sampleStates(request, sampleIntervalMs);
  let samples: StateSample[] = [];
  try {
    // 停止してから起動する（起動はソースが変わっていないので、前のビルドを使う）。コンポーネントはふつう数ミリ秒で終わるので、
    // 「シャットダウン中」が画面に描かれる前に「停止」になることがある。1つを SIGSTOP で止めておき、終わる要求を受け取れない
    // ようにして、表示を見てから動かす（10秒を過ぎると、kaidoku-dev が SIGKILL で終わらせる）。
    expect(signalComponent(target, "STOP"), `${target} のプロセス`).not.toEqual([]);
    try {
      await clickClusterButton(page, "クラスタを停止");
      await expect(componentState(page, target)).toHaveText("シャットダウン中");
    } finally {
      signalComponent(target, "CONT");
    }
    for (const name of components) {
      await expect(componentState(page, name)).toHaveText("停止", { timeout: startTimeoutMs });
    }
    await clickClusterButton(page, "クラスタを起動");
    for (const name of components) {
      await expect(componentState(page, name)).toHaveText("起動中", { timeout: startTimeoutMs });
    }
    // 1つをいまの設定値のままビルドし直す（ビルドし直しは、前のビルドを使わずに必ずビルドする）。
    const settings = currentSettings(await getSettings(request, target));
    await callWhenIdle(request, rpc("ClusterService", "RebuildComponent", { component: target, settings }));
    const progress = page.getByLabel("手順", { exact: true });
    await expect(progress).toHaveText(`ビルド（${target}）: 実行中`);
    // 手順が「完了」になるのは、API の状態が起動中になったあと。なので、止めるときに取る状態は、ビルドし直したあとの起動中になる。
    await expect(progress).toHaveText(`起動（${target}）: 完了`, { timeout: rebuildTimeoutMs });
  } finally {
    samples = await sampler.stop();
  }
  // 状態の表示は手順の表示より遅れることがある。API の最後の起動中を、画面の前の起動中と比べないように、出るまで待つ。
  await expect(componentState(page, target)).toHaveText("起動中");
  const shown = await shownStates(page);
  const labelsOf = (name: string) => new Set(shown.filter((s) => s.component === name).map((s) => s.label));

  // ビルド中、初期化中、起動中、シャットダウン中と変わる様子が出た。
  expect([...new Set(shown.map((s) => s.label))]).toEqual(
    expect.arrayContaining(["ビルド中", "初期化中", "起動中", "シャットダウン中"]),
  );
  expect([...labelsOf(target)]).toContain("ビルド中");
  // API で見えた状態（200ms 以上続いた状態）は、どれも全体図にも出た。
  for (const name of components) {
    const fromApi = [...statesOf(samples, name)].map((s) => stateLabels[s] ?? s);
    expect([...labelsOf(name)], `${name} の全体図の表示`).toEqual(expect.arrayContaining(fromApi));
  }
  // リアルタイム: API で状態が変わったのを見てから、全体図に出るまで1秒以内（API を取る間隔の分は遅れて測れる）。
  const lags = [
    {
      what: `${target} のビルド中`,
      api: firstSeen(samples, target, "building"),
      ui: shownAt(shown, target, "ビルド中", "first"),
    },
    ...components.map((name) => ({
      what: `${name} の最後の起動中`,
      api: lastEntered(samples, name, "running"),
      ui: shownAt(shown, name, "起動中", "last"),
    })),
  ];
  for (const lag of lags) {
    expect(lag.api, `${lag.what}（API）`).toBeDefined();
    expect(lag.ui, `${lag.what}（全体図）`).toBeDefined();
    expect((lag.ui ?? 0) - (lag.api ?? 0), `${lag.what} の遅れ（ms）`).toBeLessThanOrEqual(
      realtimeMs + sampleIntervalMs,
    );
  }
  expect(errors).toEqual([]);
});

// 受入条件の「ビルドが失敗する変更を入れてビルドする」は、読む画面の書き換えでビルドを失敗させる 16-rebuild.scenario.ts の
// [187] が確かめる。

test("全体図でコンポーネントをクリックする", async ({ page }) => {
  const errors = collectErrors(page);
  const target = "kube-scheduler";
  await openOverview(page);
  const diagram = page.getByLabel("コンポーネントの図");
  await diagram
    .getByRole("link")
    .filter({ has: page.getByText(target, { exact: true }) })
    .click();

  // ページを移らずに、右のパネルにそのコンポーネントの要約が出る（#711、#712）。
  const panel = page.getByRole("dialog", { name: target });
  await expect(panel).toBeVisible();
  await expect(page).toHaveURL(new RegExp(`[?&]component=${target}$`));
  await expect(panel.getByLabel("状態", { exact: true })).toHaveText("起動中");

  // パネルの「設定値」から詳細ページに移り、設定値を確かめられる。
  await panel
    .getByRole("navigation", { name: `${target} のページ` })
    .getByRole("link", { name: "設定値" })
    .click();
  await expect(page).toHaveURL(new RegExp(`/components/${target}$`));
  await expect(page.getByRole("heading", { level: 1, name: target })).toBeVisible();
  const region = settingsRegion(page, "設定値");
  await showAllSettings(region);
  const input = region.getByRole("table").getByRole("textbox").first();
  await expect(input).toBeVisible();

  // 変更できる: 値を変えると変えた値の数が出て、元に戻すと消える。
  const original = await input.inputValue();
  await input.fill(`${original}1`);
  await expect(region.getByLabel("変えた値")).toContainText("1 件の値を変えています。");
  await input.fill(original);
  await expect(region.getByLabel("変えた値")).toContainText("最後のビルドの指定から変えた値はありません。");

  // ビルドできる: 今の指定のままビルドし直して、起動し終わる。
  await rebuildOnPage(region);

  // URL を開き直すと、同じページが出る。
  const url = page.url();
  await page.goto(url);
  await expect(page).toHaveURL(url);
  await expect(page.getByRole("heading", { level: 1, name: target })).toBeVisible();
  await showAllSettings(settingsRegion(page, "設定値"));
  await expect(page.getByLabel("状態", { exact: true })).toHaveText("起動中");
  expect(errors).toEqual([]);
});
