// 読む画面（docs/decisions/0023-goal-driven-reading.md）を、実際のブラウザで確かめる。真ん中と横のパネルのソースは
// 本物の Monaco Editor で出し、今の行を真ん中に出すこと、Cmd か Ctrl を押しながらのクリックで定義を開くこと、
// 長い行の折り返し、メニューの開閉と、画面の色と色調を覚えることを見る。
// フェイクのトレース、変数、ソースの値は e2e/app/fakeRead.ts にある（トレース t-read のステップ s2 が、
// deployment_controller.go の 150 行目の syncDeployment）。
import { expect, test, type Page } from "@playwright/test";
import {
  backgroundColor,
  backgroundLightness,
  chooseColorScheme,
  chooseTone,
  clickIdentifier,
  currentLineRows,
  definitionSource,
  editorIn,
  expectCurrentLineCentered,
  frameVariables,
  readCenter,
  shownLocation,
  sideTab,
} from "./readScreen";
import { collectErrors, openAt } from "./support";

const readRoute = "/traces/t-read/read/s2";
const stepFile = "pkg/controller/deployment/deployment_controller.go";
const stepLine = 150;
const syncFile = "pkg/controller/deployment/sync.go";
const utilsFile = "pkg/controller/controller_utils.go";

/** Cmd か Ctrl を押しながらクリックする、識別子 nextHop だけの行（フェイクのソースの、開く行の2行下）。 */
const nextHopLine = /^\s*return nextHop$/;

// 真ん中のソースと横のパネルを並べても、エディタに十分な幅と高さが残る大きさにする。
test.use({ viewport: { width: 1440, height: 900 } });

/** 読む画面を開き、真ん中にステップの行のソースが出るまで待つ。 */
async function openRead(page: Page) {
  await openAt(page, readRoute);
  const center = readCenter(page);
  await expect(shownLocation(center, stepFile, stepLine)).toBeVisible();
  await expect(editorIn(center)).toBeVisible();
  return center;
}

test("ステップのページから読む画面を開くと、今の行が真ん中に出る", async ({ page }) => {
  const errors = collectErrors(page);
  await openAt(page, "/traces/t-read/steps/s2");
  await page
    .getByRole("region", { name: "ステップ", exact: true })
    .getByRole("link", { name: "読む画面で開く" })
    .click();

  const center = readCenter(page);
  const summary = center.getByLabel("ステップの概要");
  await expect(summary).toContainText("2 / 3 件目");
  await expect(summary).toContainText("kube-controller-manager");
  await expect(shownLocation(center, stepFile, stepLine)).toBeVisible();
  await expectCurrentLineCentered(center);

  // 読む画面からトレースのページのステップに戻れる。
  await center.getByRole("link", { name: "トレースの中で開く" }).click();
  await expect(page.getByRole("region", { name: "ステップ", exact: true })).toBeVisible();
  expect(errors).toEqual([]);
});

test("変数のタブに引数とローカル変数が出て、開閉のボタンで中身を開ける", async ({ page }) => {
  const errors = collectErrors(page);
  await openRead(page);
  await expect(sideTab(page, "変数")).toHaveAttribute("aria-selected", "true");

  const frame = frameVariables(page);
  const args = frame.getByRole("list", { name: "引数", exact: true });
  await expect(args.getByRole("listitem", { name: "key", exact: true })).toContainText('"default/web"');
  const locals = frame.getByRole("list", { name: "ローカル変数", exact: true });
  await expect(locals.getByRole("listitem", { name: "namespace", exact: true })).toContainText('"default"');

  // ポインタの dc を開くとポインタの先（*dc）が、*dc を開くとそのフィールドが出る。1つずつ下を開く。
  const dc = args.getByRole("listitem", { name: "dc", exact: true });
  const toggle = dc.getByRole("button", { name: "dc を開く", exact: true });
  await expect(toggle).toHaveAttribute("aria-expanded", "false");
  await toggle.click();
  await expect(toggle).toHaveAttribute("aria-expanded", "true");
  const target = dc.getByRole("list", { name: "dc の中身", exact: true });
  const deref = target.getByRole("listitem", { name: "*dc", exact: true });
  await expect(deref).toBeVisible();
  await expect(deref.getByRole("list", { name: "*dc の中身", exact: true })).toHaveCount(0);
  await deref.getByRole("button", { name: "*dc を開く", exact: true }).click();
  const fields = deref.getByRole("list", { name: "*dc の中身", exact: true });
  await expect(fields.getByRole("listitem", { name: "workers", exact: true })).toContainText("5");

  // もう1度押すと閉じる。
  await toggle.click();
  await expect(target).toHaveCount(0);
  expect(errors).toEqual([]);
});

test("変数は1行ずつに収まり、パネルを広げても、狭い画面でも、開いた値が残る", async ({ page }) => {
  const errors = collectErrors(page);
  await page.setViewportSize({ width: 1440, height: 900 });
  const center = await openRead(page);
  const frame = frameVariables(page);
  await frame.getByRole("button", { name: "dc を開く", exact: true }).click();
  await frame.getByRole("button", { name: "*dc を開く", exact: true }).click();
  const workers = frame.getByRole("listitem", { name: "workers", exact: true });
  await expect(workers).toContainText("5");

  // 値が折り返すと、行は1行の高さ（24px）の倍になる。
  const heights = () => frame.locator(".kd-var-row").evaluateAll((rows) => rows.map((r) => r.clientHeight));
  expect(Math.max(...(await heights()))).toBeLessThan(30);

  const width = async () => (await frame.boundingBox())?.width ?? 0;
  const before = await width();
  await page.getByRole("button", { name: "パネルを広げる" }).click();
  await expect.poll(width).toBeGreaterThan(before * 1.4);
  await expect(workers).toBeVisible();
  await page.getByRole("button", { name: "パネルを元の大きさに戻す" }).click();
  await expect.poll(async () => Math.abs((await width()) - before)).toBeLessThan(3);

  // 狭い画面では、コードの下にパネルを並べる。
  await page.setViewportSize({ width: 390, height: 844 });
  const top = async (l: typeof frame) => (await l.boundingBox())?.y ?? 0;
  await expect.poll(async () => (await top(frame)) > (await top(center))).toBe(true);
  await expect.poll(width).toBeGreaterThan(300);
  await expect(workers).toBeAttached();
  expect(Math.max(...(await heights()))).toBeLessThan(30);
  expect(errors).toEqual([]);
});

test("Cmd か Ctrl を押しながらクリックすると定義のタブに開き、前へ、次へ、真ん中で開くでたどれる", async ({ page }) => {
  const errors = collectErrors(page);
  const center = await openRead(page);

  // 真ん中のソースから定義を開くと、横のパネルが「定義」タブに切り替わる。真ん中のソースはそのまま。
  await clickIdentifier(center, nextHopLine, "nextHop", { definition: true });
  await expect(sideTab(page, "定義")).toHaveAttribute("aria-selected", "true");
  const side = definitionSource(page);
  await expect(shownLocation(side, syncFile, 40)).toBeVisible();
  await expect(shownLocation(center, stepFile, stepLine)).toBeVisible();
  const back = side.getByRole("button", { name: "定義の前へ" });
  const forward = side.getByRole("button", { name: "定義の次へ" });
  await expect(back).toBeDisabled();
  await expect(forward).toBeDisabled();

  // タブの中で、次の定義を開く。
  await clickIdentifier(side, nextHopLine, "nextHop", { definition: true });
  await expect(shownLocation(side, utilsFile, 20)).toBeVisible();

  // 前へと次へで、タブの中で開いた定義をたどる。
  await back.click();
  await expect(shownLocation(side, syncFile, 40)).toBeVisible();
  await expect(forward).toBeEnabled();
  await forward.click();
  await expect(shownLocation(side, utilsFile, 20)).toBeVisible();
  await expect(forward).toBeDisabled();

  // 真ん中で開くと、真ん中のソースがその定義に移り、前の位置に戻れる。タブの定義は残る。
  await side.getByRole("button", { name: "真ん中で開く" }).click();
  await expect(shownLocation(center, utilsFile, 20)).toBeVisible();
  await expectCurrentLineCentered(center);
  await expect(shownLocation(side, utilsFile, 20)).toBeVisible();
  await center.getByRole("button", { name: "前の位置に戻る" }).click();
  await expect(shownLocation(center, stepFile, stepLine)).toBeVisible();
  await expect(center.getByRole("button", { name: "前の位置に戻る" })).toHaveCount(0);
  expect(errors).toEqual([]);
});

test("メニューを畳むと、開き直しても畳んだままになる", async ({ page }) => {
  const errors = collectErrors(page);
  await openRead(page);
  const nav = page.getByRole("navigation", { name: "ページ" });
  const collapse = page.getByRole("button", { name: "メニューを畳む" });
  await expect(collapse).toHaveAttribute("aria-expanded", "true");
  await expect(nav).not.toHaveAttribute("data-rail");

  await collapse.click();
  const expand = page.getByRole("button", { name: "メニューを広げる" });
  await expect(expand).toHaveAttribute("aria-expanded", "false");
  await expect(nav).toHaveAttribute("data-rail", "true");
  // 畳んでも、ページへのリンクは名前で選べる。
  await expect(nav.getByRole("link", { name: "トレース", exact: true })).toBeVisible();

  // 開き直しても、畳んだまま。
  await openRead(page);
  await expect(page.getByRole("button", { name: "メニューを広げる" })).toHaveAttribute("aria-expanded", "false");
  await expect(nav).toHaveAttribute("data-rail", "true");

  // 広げると、開き直しても広げたまま。
  await page.getByRole("button", { name: "メニューを広げる" }).click();
  await expect(page.getByRole("button", { name: "メニューを畳む" })).toHaveAttribute("aria-expanded", "true");
  await openRead(page);
  await expect(page.getByRole("button", { name: "メニューを畳む" })).toBeVisible();
  await expect(nav).not.toHaveAttribute("data-rail");
  expect(errors).toEqual([]);
});

test("長い行を折り返すかを切り替えられ、開き直しても同じになる", async ({ page }) => {
  const errors = collectErrors(page);
  let center = await openRead(page);
  const wrap = () => center.getByRole("switch", { name: "長い行を折り返す" });
  await expect(wrap()).not.toBeChecked();
  await expect.poll(() => currentLineRows(center)).toBe(1);

  await wrap().click();
  await expect(wrap()).toBeChecked();
  await expect.poll(() => currentLineRows(center)).toBeGreaterThan(1);

  // 開き直しても、折り返したまま。
  center = await openRead(page);
  await expect(wrap()).toBeChecked();
  await expect.poll(() => currentLineRows(center)).toBeGreaterThan(1);

  await wrap().click();
  await expect(wrap()).not.toBeChecked();
  await expect.poll(() => currentLineRows(center)).toBe(1);
  expect(errors).toEqual([]);
});

test("「外へ出る」で呼び出し元のフレームのソースを開き、「中へ入る」で戻る", async ({ page }) => {
  const errors = collectErrors(page);
  const center = await openRead(page);
  const stack = center.getByRole("group", { name: "スタック" });
  await stack.getByRole("button", { name: "外へ出る" }).click();
  await expect(shownLocation(center, "/usr/local/go/src/runtime/asm_arm64.s", 1223)).toBeVisible();
  await expect(editorIn(center)).toBeVisible();
  await expect(page).toHaveURL(/[?&]frame=1(&|$)/);
  await expect(stack.getByRole("button", { name: "外へ出る" })).toBeDisabled();

  await stack.getByRole("button", { name: "中へ入る" }).click();
  await expect(shownLocation(center, stepFile, stepLine)).toBeVisible();
  await expect(page).not.toHaveURL(/frame=/);
  expect(errors).toEqual([]);
});

test("明るい色と暗い色を切り替えると、エディタの色も変わり、開き直しても同じになる", async ({ page }) => {
  const errors = collectErrors(page);
  const center = await openRead(page);
  const body = page.locator("body");
  // デフォルトは暗い色。
  await expect(page.locator("html")).toHaveAttribute("data-mantine-color-scheme", "dark");
  await expect.poll(() => backgroundLightness(editorIn(center))).toBeLessThan(0.5);
  await expect.poll(() => backgroundLightness(body)).toBeLessThan(0.5);

  await chooseColorScheme(page, "明るい");
  await expect.poll(() => backgroundLightness(editorIn(center))).toBeGreaterThan(0.5);
  await expect.poll(() => backgroundLightness(body)).toBeGreaterThan(0.5);

  // 開き直しても、明るい色のまま。
  await openRead(page);
  await expect(page.locator("html")).toHaveAttribute("data-mantine-color-scheme", "light");
  await expect.poll(() => backgroundLightness(editorIn(readCenter(page)))).toBeGreaterThan(0.5);

  await chooseColorScheme(page, "暗い");
  await expect.poll(() => backgroundLightness(editorIn(readCenter(page)))).toBeLessThan(0.5);
  expect(errors).toEqual([]);
});

test("色調を選ぶと、画面とエディタの背景の色が変わり、開き直しても同じになる", async ({ page }) => {
  const errors = collectErrors(page);
  const center = await openRead(page);
  const body = page.locator("body");
  const before = { body: await backgroundColor(body), editor: await backgroundColor(editorIn(center)) };

  await chooseTone(page, "暖かい灰色");
  await expect.poll(() => backgroundColor(body)).not.toBe(before.body);
  await expect.poll(() => backgroundColor(editorIn(center))).not.toBe(before.editor);
  const warm = { body: await backgroundColor(body), editor: await backgroundColor(editorIn(center)) };
  // 色調を替えても、暗い色の画面のまま。
  await expect.poll(() => backgroundLightness(body)).toBeLessThan(0.5);

  // 開き直しても、暖かい灰色のまま。
  await openRead(page);
  await expect(page.getByRole("banner").getByRole("combobox", { name: "色調" })).toHaveValue("warmGray");
  await expect.poll(() => backgroundColor(body)).toBe(warm.body);
  await expect.poll(() => backgroundColor(editorIn(readCenter(page)))).toBe(warm.editor);

  await chooseTone(page, "青みの灰色");
  await expect.poll(() => backgroundColor(body)).toBe(before.body);
  expect(errors).toEqual([]);
});

test("「ソースを書き換える」を入れたときだけ真ん中のソースを書き換えられ、書き換えた行に色が付き、取り消すと元に戻る", async ({
  page,
}) => {
  const errors = collectErrors(page);
  const center = await openRead(page);
  const editor = editorIn(center);
  const edit = center.getByRole("group", { name: "書き換え" });

  // 入れる前は、打っても書き換わらない。
  await editor.locator(".view-lines").click();
  await page.keyboard.type("x");
  await expect(edit).toHaveCount(0);

  await center.getByRole("switch", { name: "ソースを書き換える" }).click();
  await editor.locator(".view-lines").click();
  await page.keyboard.type("// edited");
  await expect(edit).toBeVisible();
  await expect(editor).toContainText("// edited");
  await expect(editor.locator(".kaidoku-edited-line")).toHaveCount(1);
  await expect(center.getByText(/コミットのソースから書き換えた所に色を付けています/)).toBeVisible();

  await edit.getByRole("button", { name: "書き換えを取り消す" }).click();
  await expect(edit).toHaveCount(0);
  await expect(editor).not.toContainText("// edited");
  await expect(editor.locator(".kaidoku-edited-line")).toHaveCount(0);
  expect(errors).toEqual([]);
});
