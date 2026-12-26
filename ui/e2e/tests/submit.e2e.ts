// データの送信のページの YAML のエディタ（Monaco Editor と monaco-yaml）が、実際のブラウザで動くことを確かめる（#288）。
// フェイクのバックエンドの値は e2e/app/fakeBackend.ts にある。
import { expect, test, type Page } from "@playwright/test";

const appPath = "/e2e/app/index.html";

/** ページで起きたことのうち、確かめたいものを集める。 */
function watchPage(page: Page, origin: string) {
  const errors: string[] = [];
  const external: string[] = [];
  const workers: string[] = [];
  page.on("console", (msg) => {
    if (msg.type() === "error") {
      errors.push(msg.text());
    }
  });
  page.on("pageerror", (err) => errors.push(err.message));
  page.on("request", (req) => {
    const url = new URL(req.url());
    if (!["data:", "blob:"].includes(url.protocol) && url.origin !== origin) {
      external.push(req.url());
    }
  });
  page.on("worker", (worker) => workers.push(worker.url()));
  return { errors, external, workers };
}

/** ページを開き、Pod を選んでエディタにテンプレートが入るまで待つ。 */
async function openPodEditor(page: Page) {
  await page.goto(appPath);
  await page.getByLabel("種類").selectOption({ label: "v1 Pod" });
  const editor = page.getByRole("group", { name: "マニフェスト" });
  await expect(editor.locator(".monaco-editor")).toBeVisible();
  await expect(editor.locator(".view-lines")).toContainText("restartPolicy");
  return editor;
}

/** エディタの中の、ちょうど text の字句（YAML のキーなど）。 */
const token = (editor: ReturnType<Page["getByRole"]>, text: string) =>
  editor.locator(".view-line span span").filter({ hasText: new RegExp(`^\\s*${text}$`) });

/**
 * 出ているホバー。Monaco はホバーの要素を2つ（ふつうのホバーと、行の左のマークのホバー）持ち、出ていないものには
 * hidden を付ける。
 */
const shownHover = (page: Page) => page.locator(".monaco-hover:not(.hidden)");

/** 補完の一覧を開く。 */
async function triggerSuggest(page: Page) {
  await page.keyboard.press("Escape");
  await page.keyboard.press("Control+Space");
  return page.locator(".suggest-widget.visible");
}

test("starts both workers, makes no external request and logs no error", async ({ page, baseURL }) => {
  const seen = watchPage(page, new URL(baseURL ?? "").origin);
  const editor = await openPodEditor(page);
  // ホバーの説明が出れば、yaml.worker がスキーマを読んで応えている。
  await token(editor, "kind").hover();
  await expect(shownHover(page)).toContainText("Kind is a string value");

  await expect.poll(() => seen.workers.some((u) => u.includes("editor.worker"))).toBe(true);
  await expect.poll(() => seen.workers.some((u) => u.includes("yaml.worker"))).toBe(true);
  expect(seen.external).toEqual([]);
  expect(seen.errors).toEqual([]);
});

test("shows the description of a nested field on hover", async ({ page }) => {
  const editor = await openPodEditor(page);
  await token(editor, "restartPolicy").hover();
  await expect(shownHover(page)).toContainText("Restart policy for all containers within the pod.");
});

test("suggests the fields of spec and the choices of an enum", async ({ page }) => {
  const editor = await openPodEditor(page);
  // spec の最後の行の終わりで改行し、spec の下のフィールドを補完させる。
  await editor.locator(".view-line").filter({ hasText: "restartPolicy" }).click();
  await page.keyboard.press("End");
  await page.keyboard.press("Enter");
  const fields = await triggerSuggest(page);
  await expect(fields).toContainText("nodeName");
  await expect(fields).toContainText("preemptionPolicy");

  // 値の位置では、enum の選択肢が出る。
  await page.keyboard.press("Escape");
  await page.keyboard.insertText("preemptionPolicy: ");
  const choices = await triggerSuggest(page);
  await expect(choices).toContainText("PreemptLowerPriority");
  await expect(choices).toContainText("Never");
});
