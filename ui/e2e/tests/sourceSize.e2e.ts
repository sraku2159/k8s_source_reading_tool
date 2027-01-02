// ソースコードの大きさを変える操作（文字の大きさ、画面いっぱいに広げる、横のパネルとステップの幅）を、実際のブラウザで
// 確かめる。大きさと重なりの順は jsdom では計算されないので、ここで見る。フェイクのトレースとソースは e2e/app/fakeRead.ts。
import { expect, test, type Locator, type Page } from "@playwright/test";
import { clickIdentifier, definitionSource, editorIn, expectCurrentLineCentered, readCenter } from "./readScreen";
import { collectErrors, openAt } from "./support";

const readRoute = "/traces/t-read/read/s2";
const viewport = { width: 1440, height: 900 };

test.use({ viewport });

async function openRead(page: Page): Promise<Locator> {
  await openAt(page, readRoute);
  const center = readCenter(page);
  await expect(editorIn(center)).toBeVisible();
  return center;
}

const fill = (scope: Locator) => scope.getByRole("button", { name: "画面いっぱいに広げる", exact: true });
const leave = (scope: Locator) => scope.getByRole("button", { name: "元の大きさに戻す（Esc）", exact: true });
const larger = (scope: Locator) => scope.getByRole("button", { name: "文字を大きくする", exact: true });

const boxOf = async (l: Locator) => (await l.boundingBox()) ?? { x: -1, y: -1, width: 0, height: 0 };

/** scope が画面の端から端までを覆い、いちばん前に出ていることを確かめる。 */
async function expectFilled(page: Page, scope: Locator): Promise<void> {
  const size = page.viewportSize() ?? viewport;
  await expect.poll(() => boxOf(scope)).toEqual({ x: 0, y: 0, ...size });
  // 左上（ヘッダーとメニューの場所）と左の真ん中（メニューの場所）で、いちばん前にあるのが scope の中の要素か。
  const covered = await scope.evaluate((el) =>
    [
      [4, 4],
      [4, window.innerHeight / 2],
    ].every(([x, y]) => el.contains(document.elementFromPoint(x ?? 0, y ?? 0))),
  );
  expect(covered).toBe(true);
}

/** エディタの文字の大きさ（px）。 */
const editorFontSize = (scope: Locator) =>
  editorIn(scope)
    .locator(".view-lines")
    .evaluate((el) => Number.parseFloat(getComputedStyle(el).fontSize));

test("読む画面の文字の大きさを変えても今の行が真ん中に残り、開き直しても同じ大きさになる", async ({ page }) => {
  const errors = collectErrors(page);
  let center = await openRead(page);
  await expectCurrentLineCentered(center);
  expect(await editorFontSize(center)).toBe(12);
  for (let i = 0; i < 4; i++) {
    await larger(center).click();
  }
  await expect.poll(() => editorFontSize(center)).toBe(16);
  await expectCurrentLineCentered(center);

  center = await openRead(page);
  expect(await editorFontSize(center)).toBe(16);
  await expectCurrentLineCentered(center);

  // ほかの画面で開くソースコードも同じ大きさにする。
  await openAt(page, "/traces/t-read/steps/s2");
  await page.getByRole("button", { name: /syncDeployment のソースコード$/ }).click();
  const code = page.getByRole("region", { name: "ソースコード", exact: true }).getByRole("list", { name: /行目まで$/ });
  await expect(code).toHaveCSS("font-size", "16px");
  expect(errors).toEqual([]);
});

test("読む画面のソースを画面いっぱいに広げ、ボタンと Esc で元の大きさに戻せる", async ({ page }) => {
  const errors = collectErrors(page);
  const center = await openRead(page);
  const before = await boxOf(editorIn(center));
  await fill(center).click();
  await expectFilled(page, center);
  await expect.poll(async () => (await boxOf(editorIn(center))).width).toBeGreaterThan(before.width * 1.4);
  await expectCurrentLineCentered(center);

  // Tab で、後ろに隠れた部品に移らない。
  for (let i = 0; i < 30; i++) {
    await page.keyboard.press("Tab");
    expect(await center.evaluate((el) => el.contains(document.activeElement))).toBe(true);
  }

  await leave(center).click();
  await expect.poll(() => boxOf(editorIn(center))).toEqual(before);
  await expectCurrentLineCentered(center);

  // エディタの中からも Esc で戻れる。
  await fill(center).click();
  await editorIn(center).locator(".view-lines").click();
  await page.keyboard.press("Escape");
  await expect(fill(center)).toBeVisible();
  expect(errors).toEqual([]);
});

test("広げたソースから定義を開くと、元の大きさに戻って横のパネルに出る", async ({ page }) => {
  const errors = collectErrors(page);
  const center = await openRead(page);
  await fill(center).click();
  await expectFilled(page, center);
  await clickIdentifier(center, /^\s*return nextHop$/, "nextHop", { definition: true });
  const side = definitionSource(page);
  await expect(editorIn(side)).toBeVisible();
  await expect(fill(center)).toBeVisible();

  await fill(side).click();
  await expectFilled(page, side);
  await leave(side).click();
  await expect(fill(side)).toBeVisible();
  expect(errors).toEqual([]);
});

test("横のパネルの幅は、仕切りで変えてもボタンで変えても、開き直したときに残る", async ({ page }) => {
  const errors = collectErrors(page);
  let center = await openRead(page);
  const width = async () => (await boxOf(center)).width;
  const first = await width();

  const separator = page.getByRole("separator", { name: "横のパネルの幅を変える" });
  await separator.focus();
  for (let i = 0; i < 2; i++) {
    await page.keyboard.press("ArrowRight");
  }
  await expect.poll(width).toBeGreaterThan(first + 20);
  const byKeyboard = await width();
  center = await openRead(page);
  await expect.poll(async () => Math.abs((await width()) - byKeyboard)).toBeLessThan(3);

  await page.getByRole("button", { name: "パネルを広げる", exact: true }).click();
  await expect.poll(width).toBeLessThan(first);
  const wide = await width();
  center = await openRead(page);
  await expect.poll(async () => Math.abs((await width()) - wide)).toBeLessThan(3);
  expect(errors).toEqual([]);
});

test("トレースの右のステップの幅を広げられ、そこで開いたソースコードを画面いっぱいに広げられる", async ({ page }) => {
  const errors = collectErrors(page);
  await openAt(page, "/traces/t-read/steps/s2");
  const step = page.getByRole("region", { name: "ステップ", exact: true });
  const before = (await boxOf(step)).width;
  await page.getByRole("button", { name: "ステップの幅を広げる", exact: true }).click();
  await expect.poll(async () => (await boxOf(step)).width).toBeGreaterThan(before * 1.2);

  await step.getByRole("button", { name: /syncDeployment のソースコード$/ }).click();
  const pane = step.getByRole("region", { name: "ソースコード", exact: true });
  const line = pane.getByRole("listitem", { name: "150 行目", exact: true });
  await line.scrollIntoViewIfNeeded();
  const place = await boxOf(pane);
  await fill(pane).click();
  await expectFilled(page, pane);
  // 開いた行が見え、スクロールしても、元の大きさに戻すボタンが見える。
  await expect(line).toBeInViewport();
  await expect(leave(pane)).toBeInViewport();
  await page.keyboard.press("Escape");
  await expect.poll(() => boxOf(pane)).toEqual(place);
  expect(errors).toEqual([]);
});

test("狭い画面でも、ソースを画面いっぱいに広げて戻せる", async ({ page }) => {
  const errors = collectErrors(page);
  await page.setViewportSize({ width: 390, height: 844 });
  const center = await openRead(page);
  await fill(center).click();
  await expectFilled(page, center);
  await expect(leave(center)).toBeInViewport();
  await leave(center).click();
  await expect(fill(center)).toBeVisible();
  expect(errors).toEqual([]);
});
