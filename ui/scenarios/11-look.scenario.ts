// すべてのページを、明るい色と暗い色、広い画面（1440px）と狭い画面（390px）で開き、画面の写真を残す。写真は人が見て、
// 見た目を判断する。文字と部品が横にはみ出していないことと、ブラウザの誤りが出ていないことは、ここで確かめる。
// 写真は scenarios/results/ と report に残る。
import { expect, test, type APIRequestContext, type Page } from "@playwright/test";
import { call, traces } from "./support/api";
import { ensureClusterRunning } from "./support/cluster";
import { deleteDeployments, firstStepOf, submitAndWait } from "./support/detail";
import { GoalBox, openGoalPage } from "./support/goals";
import { cleanupKubeconfig } from "./support/kubectl";
import { collectErrors, testName } from "./support/page";

const created: string[] = [];
let sample: { traceId: string; stepId: string } | undefined;

test.beforeEach(async ({ request }) => {
  await ensureClusterRunning(request);
});

test.afterAll(() => {
  deleteDeployments(created);
  cleanupKubeconfig();
});

/** 中身を写すトレースと、その syncDeployment のステップ。このファイルで1つだけ作る。 */
async function sampleStep(request: APIRequestContext) {
  if (sample === undefined) {
    const name = testName("look");
    created.push(name);
    const trace = await submitAndWait(request, name);
    const step = await firstStepOf(request, trace.id, "kcm-deployment-sync");
    sample = { traceId: trace.id, stepId: step.id };
  }
  return sample;
}

const viewports = [
  { name: "wide", width: 1440, height: 900 },
  { name: "narrow", width: 390, height: 844 },
];
const schemes = ["light", "dark"] as const;

/** 横にはみ出している要素。横に送れる枠の中にあるものは、はみ出しに数えない。 */
async function overflowing(page: Page): Promise<string[]> {
  return page.evaluate(() => {
    const width = document.documentElement.clientWidth;
    const scrollsOrClips = (el: Element) => {
      for (let p = el.parentElement; p && p !== document.body; p = p.parentElement) {
        if (getComputedStyle(p).overflowX !== "visible") {
          return true;
        }
      }
      return false;
    };
    return [...document.querySelectorAll("body *")]
      .filter((el) => {
        const r = el.getBoundingClientRect();
        return r.width > 0 && r.height > 0 && r.right > width + 1 && !scrollsOrClips(el);
      })
      .slice(0, 5)
      .map((el) => `${el.tagName} ${el.getAttribute("aria-label") ?? el.textContent?.slice(0, 40) ?? ""}`);
  });
}

/** 今のページを、2つの幅と2つの色で写し、はみ出しを確かめる。ready は、中身が出たかを待つ。 */
async function shoot(page: Page, what: string, ready: () => Promise<void>): Promise<void> {
  for (const v of viewports) {
    await page.setViewportSize({ width: v.width, height: v.height });
    for (const scheme of schemes) {
      await page.emulateMedia({ colorScheme: scheme, reducedMotion: "reduce" });
      await expect(page.locator("html")).toHaveAttribute("data-mantine-color-scheme", scheme);
      await ready();
      const path = test.info().outputPath(`${what}-${v.name}-${scheme}.png`);
      await page.screenshot({ path, fullPage: true });
      await test.info().attach(`${what} ${v.width}px ${scheme}`, { path, contentType: "image/png" });
    }
    expect.soft(await overflowing(page), `${what} を ${v.width}px で開いたときに、横にはみ出している要素`).toEqual([]);
  }
}

/** 読み込み中の表示がなく、ページのゴールの文が出るまで待つ。 */
async function settled(page: Page): Promise<void> {
  await expect(page.getByRole("navigation", { name: "ゴール" }).locator("[aria-current=page]")).not.toBeEmpty();
  await expect(page.locator(".mantine-Loader-root")).toHaveCount(0, { timeout: 2 * 60_000 });
}

/** 画面の色を OS に合わせる形で開く（emulateMedia で色を替えられるようにする）。 */
async function openWithSystemColor(page: Page, url: string): Promise<void> {
  await page.addInitScript(() => window.localStorage.setItem("mantine-color-scheme-value", "auto"));
  await page.goto(url);
}

const component = "kube-controller-manager";
const fixedPages: [string, string][] = [
  ["overview", "/"],
  ["overview-panel", `/?component=${component}`],
  ["settings", `/components/${component}`],
  ["feature-gates", "/components/kube-apiserver/feature-gates"],
  ["source", `/components/${component}/source`],
  ["code", `/components/${component}/code?file=cmd%2Fkube-controller-manager%2Fcontroller-manager.go`],
  ["edits", `/components/${component}/edits`],
  ["probes", `/components/${component}/probes`],
  ["logs", `/components/${component}/logs`],
  ["submit", "/submit"],
  ["traces", "/traces"],
  ["goals", "/goals"],
  ["breakpoints", "/breakpoints"],
  ["detailed-functions", "/detailed-functions"],
  ["snapshots", "/snapshots"],
  ["features", "/features"],
  ["disk", "/disk"],
];

for (const [what, url] of fixedPages) {
  test(`見た目: ${what}`, async ({ page }) => {
    const errors = collectErrors(page);
    await openWithSystemColor(page, url);
    await shoot(page, what, () => settled(page));
    expect(errors).toEqual([]);
  });
}

test("見た目: トレース、ステップ、読む画面、比較", async ({ page, request }) => {
  const errors = collectErrors(page);
  const { traceId, stepId } = await sampleStep(request);
  const other = (await traces(request)).find((t) => t.id !== traceId && t.finishedAt !== undefined);
  const base = `/traces/${encodeURIComponent(traceId)}`;
  const pages: [string, string][] = [
    ["trace", base],
    ["step", `${base}/steps/${encodeURIComponent(stepId)}`],
    ["read", `${base}/read/${encodeURIComponent(stepId)}`],
    ["read-steps", `${base}/read/${encodeURIComponent(stepId)}?panel=steps`],
    ["read-breakpoints", `${base}/read/${encodeURIComponent(stepId)}?panel=breakpoints`],
    ["compare", `/traces/compare?a=${encodeURIComponent(traceId)}&b=${encodeURIComponent(other?.id ?? traceId)}`],
  ];
  for (const [what, url] of pages) {
    await openWithSystemColor(page, url);
    await shoot(page, what, () => settled(page));
  }
  expect(errors).toEqual([]);
});

test.describe("ゴール", () => {
  const box = new GoalBox();

  test.beforeEach(async ({ request }) => {
    await box.start(request);
  });

  test.afterEach(async ({ request }) => {
    await box.finish(request);
  });

  test("見た目: ゴール", async ({ page, request }) => {
    const errors = collectErrors(page);
    const { traceId } = await sampleStep(request);
    const id = await box.create(request, {
      title: testName("look-goal"),
      note: "見た目を確かめるゴール",
      subgoals: [{ title: "Deployment を受け取る", done: true }, { title: "ReplicaSet を作る" }],
      traces: [traceId],
    });
    await openWithSystemColor(page, "/goals");
    await openGoalPage(page, id);
    await shoot(page, "goal", () => settled(page));
    expect(errors).toEqual([]);
  });
});

test("見た目: スナップショットの中身", async ({ page, request }) => {
  const { snapshots = [] } = await call<{
    snapshots?: { id: string; dumps?: { component: string; missing?: boolean }[] }[];
  }>(request, "SnapshotService", "ListSnapshots");
  const dump = snapshots
    .flatMap((s) => (s.dumps ?? []).map((d) => ({ ...d, id: s.id })))
    .find((d) => d.missing !== true);
  test.skip(dump === undefined, "開けるスナップショットがない。05-detail が取ったあとか、前からあるときに流す");
  const errors = collectErrors(page);
  await openWithSystemColor(page, `/snapshots/${dump?.id}/${dump?.component}`);
  await shoot(page, "snapshot-dump", () => settled(page));
  expect(errors).toEqual([]);
});
