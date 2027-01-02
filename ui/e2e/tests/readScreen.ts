// 読む画面（/traces/:traceId/read/:stepId）の操作。フェイクのバックエンドで回すテスト（read.e2e.ts）と、本物を相手にする
// シナリオ（scenarios/07-read.scenario.ts）の両方で使う。真ん中と横のパネルのソースは Monaco Editor で出すので、
// 行の中の識別子の位置は、エディタが描いた行の DOM から求める。
import { expect, type Locator, type Page } from "@playwright/test";

/** 真ん中の、今のステップのソース。 */
export const readCenter = (page: Page) => page.getByRole("region", { name: "今のステップのソース", exact: true });

/** 真ん中に出した、ブレークポイントで止まったところのソース。 */
export const stopSource = (page: Page) => page.getByRole("region", { name: "止まったところのソース", exact: true });

/** 横のパネルの「定義」タブの、開いた定義のソース。 */
export const definitionSource = (page: Page) => page.getByRole("region", { name: "定義のソース", exact: true });

/** 横のパネルの「変数」タブの、記録したスタックと、選んだフレームの引数とローカル変数。 */
export const frameVariables = (page: Page) => page.getByRole("region", { name: "スタックと変数", exact: true });

/** 横のパネルのタブ。 */
export const sideTab = (page: Page, name: "変数" | "前後のステップ" | "定義" | "ブレークポイント") =>
  page.getByRole("tablist", { name: "横のパネル" }).getByRole("tab", { name, exact: true });

/** ソースの見出しの、開いている位置（path:line）。 */
export const shownLocation = (scope: Locator, path: string, line: number) =>
  scope.getByText(`${path}:${line}`, { exact: true });

/** scope の中の Monaco Editor。 */
export const editorIn = (scope: Locator) => scope.locator(".monaco-editor").first();

/** エディタが描いている行の文字（画面に出ている範囲だけ）。 */
export const editorLines = (scope: Locator) => editorIn(scope).locator(".view-lines");

/** 今の行の色（読む画面が今の行に付ける色の飾り）。長い行を折り返すと、折り返した行ごとに1つずつ付く。 */
const currentLineMarks = (scope: Locator) => editorIn(scope).locator(".view-overlays .kaidoku-current-line");

/** エディタの今の行が、エディタの高さの真ん中（上下に1行半まで）に出ていることを確かめる。 */
export async function expectCurrentLineCentered(scope: Locator): Promise<void> {
  const mark = currentLineMarks(scope).first();
  await expect(mark).toBeVisible();
  await expect
    .poll(
      async () => {
        const editor = await editorIn(scope).boundingBox();
        const line = await mark.boundingBox();
        if (!editor || !line || line.height === 0) {
          return Number.POSITIVE_INFINITY;
        }
        return Math.abs(line.y + line.height / 2 - (editor.y + editor.height / 2)) / line.height;
      },
      { message: "今の行とエディタの真ん中の差（行の数）" },
    )
    .toBeLessThanOrEqual(1.5);
}

/** 今の行が、画面で何行に分かれて出ているか（折り返していなければ 1）。 */
export async function currentLineRows(scope: Locator): Promise<number> {
  return editorIn(scope).evaluate((el) => {
    const lineHeight = el.querySelector(".view-line")?.getBoundingClientRect().height ?? 0;
    if (lineHeight === 0) {
      return 0;
    }
    const marks = [...el.querySelectorAll(".view-overlays .kaidoku-current-line")];
    const total = marks.reduce((sum, m) => sum + m.getBoundingClientRect().height, 0);
    return Math.round(total / lineHeight);
  });
}

/**
 * エディタが描いている行のうち、文字が line に合う最初の行の、識別子 name の真ん中の位置（ページの中の座標）。
 * エディタは空白を改行しない空白（U+00A0）で描くので、ふつうの空白に直してから合わせる。
 */
async function identifierPoint(scope: Locator, line: RegExp, name: string): Promise<{ x: number; y: number }> {
  let point: { x: number; y: number } | undefined;
  // エディタが行を描き終えるまで待つ。
  await expect
    .poll(
      async () => {
        point = await findIdentifier(scope, line, name);
        return point !== undefined;
      },
      { message: `画面に出ている ${String(line)} の行の ${name}` },
    )
    .toBe(true);
  return point ?? { x: 0, y: 0 };
}

/** identifierPoint の1回分。見つからなければ undefined。 */
function findIdentifier(scope: Locator, line: RegExp, name: string): Promise<{ x: number; y: number } | undefined> {
  return editorIn(scope).evaluate(
    (el, { source, flags, name }) => {
      const pattern = new RegExp(source, flags);
      const word = new RegExp(`(?<![A-Za-z0-9_])${name}(?![A-Za-z0-9_])`);
      for (const row of el.querySelectorAll(".view-line")) {
        const text = (row.textContent ?? "").replace(/\u00a0/g, " ");
        const found = pattern.test(text) ? word.exec(text) : null;
        if (!found) {
          continue;
        }
        const start = found.index;
        const end = start + name.length;
        const range = document.createRange();
        const walker = document.createTreeWalker(row, NodeFilter.SHOW_TEXT);
        let offset = 0;
        let started = false;
        for (let node = walker.nextNode(); node; node = walker.nextNode()) {
          const length = node.textContent?.length ?? 0;
          if (!started && start < offset + length) {
            range.setStart(node, start - offset);
            started = true;
          }
          if (started && end <= offset + length) {
            range.setEnd(node, end - offset);
            const rect = range.getBoundingClientRect();
            return { x: rect.x + rect.width / 2, y: rect.y + rect.height / 2 };
          }
          offset += length;
        }
      }
      return undefined;
    },
    { source: line.source, flags: line.flags, name },
  );
}

/**
 * scope のエディタの、文字が line に合う行の識別子 name をクリックする。definition なら、Cmd（Mac）か Ctrl を
 * 押しながらクリックする（読む画面では、その定義を横のパネルの「定義」タブに開く）。
 */
export async function clickIdentifier(
  scope: Locator,
  line: RegExp,
  name: string,
  { definition = false }: { definition?: boolean } = {},
): Promise<void> {
  const { x, y } = await identifierPoint(scope, line, name);
  const page = scope.page();
  const modifier = process.platform === "darwin" ? "Meta" : "Control";
  if (definition) {
    await page.keyboard.down(modifier);
  }
  try {
    await page.mouse.click(x, y);
  } finally {
    if (definition) {
      await page.keyboard.up(modifier);
    }
  }
}

/** エディタの行番号の左に出ている、ブレークポイントの形（kind は置いたものの状態。lineBreakpoints.ts の BreakpointMarkKind）。 */
export const gutterMarks = (scope: Locator, kind: string) => editorIn(scope).locator(`.kaidoku-bp-${kind}`);

/** scope のエディタの、文字が line に合う行の、行番号の左をクリックする。name は、その行にある識別子。 */
export async function clickGutter(scope: Locator, line: RegExp, name: string): Promise<void> {
  const { y } = await identifierPoint(scope, line, name);
  const margin = await editorIn(scope).locator(".margin").first().boundingBox();
  expect(margin, "エディタの行番号の所の位置").not.toBeNull();
  await scope.page().mouse.click((margin?.x ?? 0) + 8, y);
}

/**
 * el の背景の色の明るさ（0 が黒、1 が白）。色が読めないときと、背景が透明なときは NaN（どの大小の比べ方でも
 * 失敗にする）。
 */
export async function backgroundLightness(el: Locator): Promise<number> {
  return el.evaluate((node) => {
    const m = /rgba?\((\d+),\s*(\d+),\s*(\d+)(?:,\s*([\d.]+))?\)/.exec(getComputedStyle(node).backgroundColor);
    if (!m || (m[4] !== undefined && Number(m[4]) === 0)) {
      return Number.NaN;
    }
    const [r, g, b] = [m[1], m[2], m[3]].map(Number);
    return (0.2126 * (r ?? 0) + 0.7152 * (g ?? 0) + 0.0722 * (b ?? 0)) / 255;
  });
}

/** 要素の背景の色（getComputedStyle の rgb(...) の文字列）。 */
export async function backgroundColor(el: Locator): Promise<string> {
  return el.evaluate((node) => getComputedStyle(node).backgroundColor);
}

/** ヘッダーの「色調」で、背景と線の灰色の色調を選ぶ。 */
export async function chooseTone(page: Page, label: string): Promise<void> {
  await page.getByRole("banner").getByRole("combobox", { name: "色調" }).selectOption({ label });
}

/** ヘッダーの「画面の色」で、明るい色か暗い色を選ぶ。 */
export async function chooseColorScheme(page: Page, label: "明るい" | "暗い"): Promise<void> {
  await page.getByRole("banner").getByText(label, { exact: true }).click();
  await expect(page.locator("html")).toHaveAttribute(
    "data-mantine-color-scheme",
    label === "明るい" ? "light" : "dark",
  );
}
