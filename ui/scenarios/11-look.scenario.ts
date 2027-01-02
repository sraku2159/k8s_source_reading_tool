// すべてのページを、明るい色と暗い色、広い画面（1440px）と狭い画面（390px）で開き、画面の写真を残す。写真は人が見て、
// 見た目を判断する。文字と部品が横にはみ出していないことと、ブラウザのエラーが出ていないことは、ここで確かめる。
// 写真は scenarios/results/ と report に残る。
import { expect, test, type APIRequestContext, type Page } from "@playwright/test";
import { traces } from "./support/api";
import { ensureClusterRunning } from "./support/cluster";
import {
  deleteDeployments,
  deleteSnapshots,
  firstStepOf,
  snapshotWhileSubmitting,
  submitAndWait,
} from "./support/detail";
import { components } from "./support/env";
import { GoalBox, openGoalPage } from "./support/goals";
import { cleanupKubeconfig } from "./support/kubectl";
import { collectErrors, openOverview, testName } from "./support/page";

const created: string[] = [];
let sample: { traceId: string; stepId: string } | undefined;

test.beforeEach(async ({ request }) => {
  await ensureClusterRunning(request);
});

test.afterAll(() => {
  deleteDeployments(created);
  cleanupKubeconfig();
});

/** 中身をコピーするトレースと、その syncDeployment のステップ。このファイルで1つだけ作る。 */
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

/** 今のページを、2つの幅と2つの色でコピーし、はみ出しを確かめる。ready は、中身が出たかを待つ。 */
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

/** 読み込み中の表示がなく、ページのゴールの文が出て、横から出るパネルなどの終わりのある動きが済むまで待つ。 */
async function settled(page: Page): Promise<void> {
  await expect(page.getByRole("navigation", { name: "ゴール" }).locator("[aria-current=page]")).not.toBeEmpty();
  await expect(page.locator(".mantine-Loader-root")).toHaveCount(0, { timeout: 2 * 60_000 });
  await expect
    .poll(() =>
      page.evaluate(
        () =>
          document
            .getAnimations()
            .filter((a) => a.playState === "running" && a.effect?.getComputedTiming().endTime !== Infinity).length,
      ),
    )
    .toBe(0);
}

/**
 * 画面の色を OS に合わせる形で開く（emulateMedia で色を替えられるようにする）。動きを減らす設定は、開く前に入れる。あとから入れると、
 * 開いたときに横から出るパネルが、まだ画面の外にあるうちに写り、はみ出しに数えることがある。
 */
async function openWithSystemColor(page: Page, url: string): Promise<void> {
  await page.emulateMedia({ reducedMotion: "reduce" });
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
  ["tool-settings", "/settings"],
];

for (const [what, url] of fixedPages) {
  test(`見た目: ${what}`, async ({ page }) => {
    const errors = collectErrors(page);
    await openWithSystemColor(page, url);
    if (what === "overview-panel") {
      await expect(page.getByRole("dialog", { name: component })).toBeVisible();
    }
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

test("狭い画面（390px）でも、全体図のすべてのコンポーネントが、最初から図の中に入っている", async ({ page }) => {
  const errors = collectErrors(page);
  await page.setViewportSize({ width: 390, height: 844 });
  await openOverview(page);
  const diagram = page.getByLabel("コンポーネントの図");
  for (const name of components) {
    const node = diagram.getByRole("link").filter({ has: page.getByText(name, { exact: true }) });
    // 動かさずに、枠の中に全部入る（図は最初に全体が入る大きさにする）。
    await expect
      .poll(async () => {
        const [outer, inner] = await Promise.all([diagram.boundingBox(), node.boundingBox()]);
        return (
          outer !== null &&
          inner !== null &&
          inner.x >= outer.x - 1 &&
          inner.y >= outer.y - 1 &&
          inner.x + inner.width <= outer.x + outer.width + 1 &&
          inner.y + inner.height <= outer.y + outer.height + 1
        );
      }, `${name} が図の中にある`)
      .toBe(true);
  }
  expect(errors).toEqual([]);
});

test("[241] 狭い画面（390px）でも、部品の一覧の色の値が切れず、途中で折り返さない", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto("/dev/components");
  const table = page.getByRole("table").filter({ hasText: "--kd-surface-app" });
  await expect(table.first()).toBeVisible();
  const cut = await table.evaluateAll((tables) =>
    tables.flatMap((t) => {
      const right = t.closest("section")?.getBoundingClientRect().right ?? 0;
      return [...t.querySelectorAll("code")]
        .filter((c) => c.getBoundingClientRect().right > right + 1)
        .map((c) => c.textContent ?? "");
    }),
  );
  expect(cut).toEqual([]);
  // 値は、16進の途中で折り返さない（1行に収まっている）。
  const values = table.locator("code").filter({ hasText: /^#[0-9a-f]{6}$/i });
  expect(await values.count()).toBeGreaterThan(0);
  const wrapped = await values.evaluateAll((codes) =>
    codes.filter((c) => c.getClientRects().length > 1).map((c) => c.textContent ?? ""),
  );
  expect(wrapped).toEqual([]);
});

test("見た目: スナップショットの中身", async ({ page, request }) => {
  test.setTimeout(20 * 60_000);
  const errors = collectErrors(page);
  const name = testName("look-snapshot");
  created.push(name);
  const taken: string[] = [];
  try {
    const { snapshotId } = await snapshotWhileSubmitting(request, name, taken);
    await openWithSystemColor(page, `/snapshots/${snapshotId}/kube-controller-manager`);
    await expect(page.getByLabel("goroutine の数")).toContainText("goroutine は", { timeout: 5 * 60_000 });
    await shoot(page, "snapshot-dump", () => settled(page));
  } finally {
    await deleteSnapshots(request, taken);
  }
  expect(errors).toEqual([]);
});
