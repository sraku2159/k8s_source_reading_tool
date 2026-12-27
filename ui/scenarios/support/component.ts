// コンポーネントの詳細ページ（設定値、feature gate、参照先、ログ）と、クラスタの操作を試すシナリオの部品。
// 01-cluster と 03-overview で使う。
import { spawnSync } from "node:child_process";
import { expect, type APIRequestContext, type Locator, type Page, type Response } from "@playwright/test";
import { call, clusterStatus, type ComponentState, post, settledRunning, statuses } from "./api";
import { components, kubeSourceBox } from "./env";
import { isCallOf, type MethodName, type Rpc, rpc } from "./rpc";

/** ビルドし直してから起動し終わるまで待つ時間。kube-apiserver の make は数分かかる。 */
export const rebuildTimeoutMs = Number(process.env.KAIDOKU_REBUILD_TIMEOUT_MS ?? 20 * 60_000);

/** 別の操作が進行中（aborted）のあいだ、操作を始め直して待つ時間。 */
export const idleTimeoutMs = Number(process.env.KAIDOKU_IDLE_TIMEOUT_MS ?? 10 * 60_000);

/**
 * クラスタの操作のボタンを押してから、その RPC の応答が届くまで待つ時間。バックエンドは操作を始めたらすぐに答えるので、
 * これより長くかかるなら、呼び出しが出ていないか、URL の見分け方が間違っている。
 */
const answerTimeoutMs = 60_000;

/** ビルド用のコンテナの名前（ツールの導入を確かめるのに使う）。 */
export const buildBox = process.env.KAIDOKU_BUILD_BOX ?? "kaidoku-build";

export interface FlagSetting {
  name: string;
  type?: string;
  default?: string;
  description?: string;
  section?: string;
  value?: string;
  loaded?: string;
}

export interface FeatureGateSetting {
  name: string;
  default?: boolean;
  stage?: string;
  lockToDefault?: boolean;
  enabled?: boolean;
  loaded?: boolean;
}

export interface SettingsResponse {
  flags: FlagSetting[];
  featureGates: FeatureGateSetting[];
  running: boolean;
}

/** RebuildComponent に渡す設定値（common.v1.Settings の JSON）。 */
export interface SettingsInput {
  flags: Record<string, string>;
  featureGates: Record<string, boolean>;
}

export interface PreparedSource {
  name?: string;
  rule?: string;
  build?: {
    resolved?: { spec?: { location?: string; ref?: string; workingTree?: boolean }; commit?: string };
    dir?: string;
    goVersion?: string;
  };
  dependency?: {
    from?: string;
    fromCommit?: string;
    version?: { name?: string; version?: string; file?: string; line?: string };
    expected?: { location?: string; ref?: string };
    differs?: boolean;
    checkError?: string;
  };
}

/** API で取った状態の一覧と、取った時刻（Date.now のミリ秒）。 */
export interface StateSample {
  at: number;
  states: ComponentState[];
}

/** component の設定値と feature gate（GetComponentSettings）。 */
export async function getSettings(request: APIRequestContext, component: string): Promise<SettingsResponse> {
  const res = await call<Partial<SettingsResponse>>(
    request,
    rpc("ClusterService", "GetComponentSettings", { component }),
  );
  return { flags: res.flags ?? [], featureGates: res.featureGates ?? [], running: res.running ?? false };
}

/** 最後のビルドで指定した設定値（指定のないものは持たない）。ビルドし直しても今の指定を保つのに使う。 */
export function currentSettings(res: SettingsResponse): SettingsInput {
  const flags: Record<string, string> = {};
  for (const f of res.flags) {
    if (f.value !== undefined) {
      flags[f.name] = f.value;
    }
  }
  const featureGates: Record<string, boolean> = {};
  for (const g of res.featureGates) {
    if (g.enabled !== undefined) {
      featureGates[g.name] = g.enabled;
    }
  }
  return { flags, featureGates };
}

/** 2つの設定値の指定が同じか（並びは問わない）。 */
export function sameSettings(a: SettingsInput, b: SettingsInput): boolean {
  const sorted = (r: Record<string, unknown>) =>
    JSON.stringify(Object.entries(r).sort(([x], [y]) => x.localeCompare(y)));
  return sorted(a.flags) === sorted(b.flags) && sorted(a.featureGates) === sorted(b.featureGates);
}

/** 各コンポーネントのソース（ListSources）。 */
export async function listSources(request: APIRequestContext): Promise<Map<string, PreparedSource>> {
  const res = await call<{ sources?: { component: string; source?: PreparedSource }[] }>(
    request,
    rpc("ClusterService", "ListSources"),
  );
  return new Map((res.sources ?? []).map((s) => [s.component, s.source ?? {}]));
}

/**
 * クラスタの操作の RPC を呼ぶ。別の操作が進行中（409 aborted）なら、終わるまで呼び直す
 * （起動は、4つが動いたあとも Node をそろえる手順が続くため、すぐには次の操作を受け付けない）。
 */
export async function callWhenIdle(request: APIRequestContext, operation: Rpc, timeout = idleTimeoutMs): Promise<void> {
  await expect(async () => {
    const res = await post(request, operation);
    expect(res.status(), `${operation.name}: ${await res.text()}`).toBe(200);
  }).toPass({ timeout, intervals: [2_000, 5_000] });
}

/** すべてのコンポーネントが state になるまで待つ。 */
export async function waitAllState(request: APIRequestContext, state: string, timeout = idleTimeoutMs): Promise<void> {
  await expect
    .poll(
      async () =>
        (await statuses(request))
          .filter((s) => s.state === state)
          .map((s) => s.component)
          .sort(),
      {
        timeout,
        intervals: [2_000, 5_000],
      },
    )
    .toEqual([...components].sort());
}

/**
 * component を settings でビルドし直し（API）、その指定でまた動くまで待つ。変えた設定値を元に戻すときに使う。
 * 今の指定が settings と同じなら何もしない。
 */
export async function restoreSettings(
  request: APIRequestContext,
  component: string,
  settings: SettingsInput,
): Promise<void> {
  if (sameSettings(currentSettings(await getSettings(request, component)), settings)) {
    return;
  }
  await callWhenIdle(request, rpc("ClusterService", "RebuildComponent", { component, settings }));
  await expect
    .poll(
      async () =>
        sameSettings(currentSettings(await getSettings(request, component)), settings) &&
        settledRunning(await clusterStatus(request), components),
      { timeout: rebuildTimeoutMs, intervals: [5_000, 15_000] },
    )
    .toBe(true);
}

/** 詳細ページの設定値の一覧（または feature gate の一覧）の区画。 */
export const settingsRegion = (page: Page, name: "設定値" | "feature gate") => page.getByRole("region", { name });

/** 設定値の一覧で、--name の行。 */
export const flagRow = (page: Page, name: string) =>
  page.getByRole("row").filter({ has: page.getByLabel(`--${name} の値`, { exact: true }) });

/** feature gate の一覧で、name の行。 */
export const gateRow = (page: Page, name: string) =>
  page.getByRole("row").filter({ has: page.getByLabel(`${name} を有効にする`, { exact: true }) });

/** 設定値の行の「起動時に読んだ値」の列（値、デフォルト値、起動時に読んだ値、説明の3つめ）。 */
export const flagLoadedCell = (row: Locator) => row.getByRole("cell").nth(2);

/** feature gate の行の「起動時に読んだ値」の列（有効、デフォルト値、ステージ、起動時に読んだ値、KEP の4つめ）。 */
export const gateLoadedCell = (row: Locator) => row.getByRole("cell").nth(3);

/**
 * 設定値の一覧（または feature gate の一覧）で「デフォルトから変えたものだけ」をオフにし、すべての行を表に出す
 * （ページを開いた直後は、デフォルトから変えたものだけを出す）。
 */
export async function showAllSettings(region: Locator): Promise<void> {
  await region.getByRole("switch", { name: "デフォルトから変えたものだけ" }).setChecked(false);
  await expect(region.getByRole("table")).toBeVisible();
}

/**
 * ページ全体が画面の高さの 1.6 倍までに収まっていることを確かめる。設定値、feature gate、ログの一覧は 70vh で切って中を
 * スクロールさせるので、すべての行を出してもページは縦に伸びない（#523。Mac の確認では設定値のページが約 14,000px あった）。
 */
export async function expectPageFitsScreen(page: Page, what: string): Promise<void> {
  const { scroll, inner, parts } = await page.evaluate(() => ({
    scroll: document.documentElement.scrollHeight,
    inner: window.innerHeight,
    // 落ちたときに、どこが高いかを読めるようにする。
    parts: [...document.querySelectorAll("main section section > *")].map(
      (e) => `${Math.round(e.getBoundingClientRect().height)}px ${(e.textContent ?? "").trim().slice(0, 20)}`,
    ),
  }));
  expect(scroll, `${what} のページの高さ（画面の高さ ${inner}px、中身は ${parts.join(" / ")}）`).toBeLessThanOrEqual(
    inner * 1.6,
  );
}

/** component の設定値のページを開き、すべての行を出した一覧が出るまで待つ。 */
export async function openSettings(page: Page, component: string, sub = ""): Promise<Locator> {
  await page.goto(`/components/${component}${sub ? `/${sub}` : ""}`);
  const region = settingsRegion(page, sub === "feature-gates" ? "feature gate" : "設定値");
  await showAllSettings(region);
  return region;
}

/**
 * 設定値の区画の「ビルドし直す」を押し、ビルドし直して起動し終わるまで待つ。別の操作が進行中なら、終わって押せるようになるまで待つ。
 * 前の通知が残っていると終わりを見分けられないので、開き直したページで呼ぶ。
 */
export async function rebuildOnPage(region: Locator): Promise<void> {
  await pressRebuild(region);
  await expect(region.getByRole("status")).toHaveText("ビルドし直して、起動しました。", { timeout: rebuildTimeoutMs });
  await expect(region.getByRole("alert", { name: "ビルドし直しの失敗" })).toHaveCount(0);
}

/** 設定値の区画の「ビルドし直す」を押し、始まるまで待つ。終わりは待たない。 */
export async function pressRebuild(region: Locator): Promise<void> {
  await pressForCall(region.page(), "RebuildComponent", () =>
    region.getByRole("button", { name: "ビルドし直す" }).click({ timeout: idleTimeoutMs }),
  );
}

/**
 * press で画面のボタンを押し、ClusterService の method の呼び出しが通るまで待つ。別の操作が進行中で断られたら（409 aborted）、
 * 押し直す。ほかのエラーと、応答が見つからないときは、待ち続けずに失敗する。
 */
async function pressForCall(
  page: Page,
  method: MethodName<"ClusterService">,
  press: () => Promise<void>,
): Promise<void> {
  const deadline = Date.now() + idleTimeoutMs;
  let res = await answerTo(page, method, press);
  while (res.status() === 409 && Date.now() < deadline) {
    await page.waitForTimeout(3_000);
    res = await answerTo(page, method, press);
  }
  expect(res.status(), `${method} の応答`).toBe(200);
}

/** press のあいだか、そのあと answerTimeoutMs までに届いた、ClusterService の method の応答を返す。なければ、届いた API の応答を挙げて失敗する。 */
async function answerTo(
  page: Page,
  method: MethodName<"ClusterService">,
  press: () => Promise<void>,
): Promise<Response> {
  const seen: Response[] = [];
  const onResponse = (r: Response) => seen.push(r);
  const answer = () => seen.find((r) => isCallOf(r.url(), "ClusterService", method));
  page.on("response", onResponse);
  try {
    await press();
    const deadline = Date.now() + answerTimeoutMs;
    while (!answer() && Date.now() < deadline) {
      await page.waitForTimeout(100);
    }
  } finally {
    page.off("response", onResponse);
  }
  const found = answer();
  if (!found) {
    const calls = seen.filter((r) => r.request().method() === "POST").map((r) => `${r.status()} ${r.url()}`);
    throw new Error(
      `ボタンを押してから ${answerTimeoutMs / 1000} 秒待っても、ClusterService/${method} の応答がない。届いた応答: ${calls.join(", ") || "なし"}`,
    );
  }
  return found;
}

/** 全体図のクラスタの操作のボタンと、その操作の RPC、確認の画面で押すボタン。 */
const clusterButtons = {
  クラスタを起動: { method: "StartCluster", confirm: { dialog: "起動の前の確認", button: "この内容で起動" } },
  クラスタを停止: { method: "StopCluster", confirm: undefined },
  データを初期化: { method: "ResetData", confirm: { dialog: "データを初期化する前の確認", button: "データを消す" } },
} as const;

/**
 * 全体図のクラスタの操作のボタンを押し、確認があれば通して、操作が始まるまで待つ。別の操作が進行中のあいだはボタンを押せないので、
 * 終わるまで待つ。
 */
export async function clickClusterButton(page: Page, label: keyof typeof clusterButtons): Promise<void> {
  const controls = page.getByRole("region", { name: "クラスタの操作" });
  const { method, confirm } = clusterButtons[label];
  await pressForCall(page, method, async () => {
    const dialog = confirm && page.getByRole("dialog", { name: confirm.dialog });
    // 断られたあとは、確認が開いたまま残っている。
    if (await dialog?.isVisible()) {
      await page.keyboard.press("Escape");
      await expect(dialog as Locator).toBeHidden();
    }
    await controls.getByRole("button", { name: label }).click({ timeout: idleTimeoutMs });
    await dialog?.getByRole("button", { name: confirm?.button }).click();
  });
}

/** 状態を取り続けた記録。stop で、もう1回取ってから止め、取った状態の一覧を返す（2回目からは、同じ一覧を返すだけ）。 */
interface StateSampler {
  stop: () => Promise<StateSample[]>;
}

/**
 * API で状態を intervalMs ごとに取り続ける（ビルドし直しのあいだ、ほかのコンポーネントが動き続けたかを見る。
 * 全体図に状態が出るまでの遅れを測る基準にもする）。最後に取ってから stop までのあいだに変わった状態も記録に入るように、
 * stop でもう1回取る。
 */
export function sampleStates(request: APIRequestContext, intervalMs = 1_000): StateSampler {
  const samples: StateSample[] = [];
  let running = true;
  const sample = async () => {
    const states = await statuses(request);
    samples.push({ at: Date.now(), states });
  };
  const loop = (async () => {
    while (running) {
      await sample();
      await new Promise((r) => setTimeout(r, intervalMs));
    }
  })();
  const finish = async () => {
    running = false;
    await loop;
    await sample();
    return samples;
  };
  let finished: Promise<StateSample[]> | undefined;
  return { stop: () => (finished ??= finish()) };
}

/** 記録の中で、component がとった状態の集まり。 */
export function statesOf(samples: readonly StateSample[], component: string): Set<string> {
  return new Set(samples.flatMap((s) => s.states.filter((c) => c.component === component).map((c) => c.state ?? "")));
}

/** 空白（改行と字下げを含む）を1つの空白にそろえる。--help の折り返しと画面の表示を比べるのに使う。 */
export const squash = (s: string) => s.replace(/\s+/g, " ").trim();

/** コンポーネントのバイナリの、ソースのディレクトリからの場所（builder/kubernetes と builder/etcd の計画と同じ）。 */
function binaryPath(component: string, sourceDir: string): string {
  return component === "etcd" ? `${sourceDir}/_kaidoku/bin/etcd` : `${sourceDir}/_output/bin/${component}`;
}

/**
 * バックエンドのコンテナで、参照先からビルドしたバイナリの --help を動かし、標準出力を返す（設定値の説明の元と同じもの。
 * flagdocsource/help と同じく、端末をつながないので折り返さない）。
 */
export function helpOutput(component: string, sourceDir: string): string {
  const res = spawnSync("docker", ["exec", kubeSourceBox, binaryPath(component, sourceDir), "--help"], {
    encoding: "utf8",
    maxBuffer: 16 << 20,
  });
  expect(res.stdout, `${component} --help: ${res.stderr}`).not.toBe("");
  return res.stdout;
}

/**
 * 設定値の説明が --help に書かれているか。pflag は説明の末尾に " (default 値)" と " (DEPRECATED: 理由)" を足し、
 * 設定値の説明はデフォルト値の部分だけを外すので、両方があるときは前後に分けて探す。
 */
export function describedInHelp(help: string, description: string): boolean {
  const text = squash(help);
  const marker = " (DEPRECATED: ";
  const i = description.lastIndexOf(marker);
  const parts = i >= 0 ? [description.slice(0, i), description.slice(i)] : [description];
  return parts.every((p) => text.includes(squash(p)));
}

/** docker の名前で、running のコンテナの名前の一覧。 */
export function runningBoxes(): string[] {
  const res = spawnSync(
    "docker",
    ["ps", "--filter", "name=^kaidoku-", "--filter", "status=running", "--format", "{{.Names}}"],
    { encoding: "utf8" },
  );
  expect(res.status, `docker ps: ${res.stderr}`).toBe(0);
  return res.stdout.split("\n").filter((l) => l !== "");
}

/** box の中でコマンドを動かし、標準出力を返す。 */
export function execInBox(box: string, args: readonly string[]): string {
  const res = spawnSync("docker", ["exec", box, ...args], { encoding: "utf8" });
  expect(res.status, `docker exec ${box} ${args.join(" ")}: ${res.stderr}`).toBe(0);
  return res.stdout;
}

/** dl の中で、term の dt に続く dd。 */
export const definitionOf = (scope: Locator, term: string) =>
  scope.locator("dt", { hasText: new RegExp(`^${term}$`) }).locator("xpath=following-sibling::dd[1]");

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

/**
 * どのコンポーネントの設定値のページにも、すべての設定値が、値（指定した値か空）、デフォルト値、説明とともに出ていて、説明が、
 * 動いているバイナリの --help の説明文と一致するのを確かめる。
 */
export async function expectFlagsListed(page: Page, request: APIRequestContext): Promise<void> {
  const sources = await listSources(request);
  for (const component of components) {
    const res = await getSettings(request, component);
    expect(res.flags.length, `${component} の設定値の数`).toBeGreaterThan(0);
    await openSettings(page, component);
    await expectPageFitsScreen(page, `${component} の設定値`);
    const rows = await readFlagTable(page);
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
    const help = helpOutput(component, sources.get(component)?.build?.dir ?? "");
    const notInHelp = res.flags.filter((f) => !describedInHelp(help, f.description ?? "")).map((f) => f.name);
    expect(notInHelp, `${component} の --help にない説明`).toEqual([]);
  }
}
