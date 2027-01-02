// ソースコードのページと、ビルドしない書き換えのうち、06-source と 08-edit にない操作を、本物の kaidoku-dev で確かめる。
// 名前の頭の [番号] は、画面と操作の一覧の番号。行の番号は v1.36.0 のもの。
import { expect, test } from "@playwright/test";
import { editorLines, readCenter } from "../e2e/tests/readScreen";
import { deleteDeployments, firstStepOf, submitAndWait, syncDeploymentFn } from "./support/detail";
import { cleanupKubeconfig } from "./support/kubectl";
import { collectErrors, testName } from "./support/page";
import { lineAt } from "./support/lines";
import { codeUrl, lineDetails, locationOf, sourceLine, sourcePane } from "./support/source";

const kcm = "kube-controller-manager";
const controllerFile = "pkg/controller/deployment/deployment_controller.go";
/** func (dc *DeploymentController) syncDeployment( の行。 */
const syncDeploymentLine = lineAt(589, 596);

const created: string[] = [];

test.afterAll(() => {
  deleteDeployments(created);
  cleanupKubeconfig();
});

test("[85][86] パスで開き、ほかのコンポーネントのソースコードに移る", async ({ page }) => {
  const errors = collectErrors(page);
  await page.goto(`/components/${kcm}/code`);
  const open = page.getByRole("textbox", { name: "パスで開く" });
  const button = page.getByRole("button", { name: "開く", exact: true });
  await expect(button).toBeDisabled();
  // 前後の / と空白は、あってもなくても同じファイルを開く。
  await open.fill(` /${controllerFile} `);
  await button.click();
  await expect(locationOf(sourcePane(page), controllerFile, 1)).toBeVisible();
  // 開いたファイルのディレクトリの一覧も出て、開いたファイルが分かる。
  const listing = page.getByRole("list", { name: "pkg/controller/deployment の中身" });
  await expect(listing.getByRole("link", { name: "deployment_controller.go", exact: true })).toHaveAttribute(
    "aria-current",
    "page",
  );

  // ないファイルは、理由を出す。
  await open.fill("pkg/check9-no-such-file.go");
  await button.click();
  await expect(sourcePane(page).getByRole("alert").or(page.getByRole("alert")).first()).toBeVisible();

  // 見出しの横で、別のリポジトリからビルドした etcd に切り替えると、同じ「ソースコード」のページのまま、etcd のソースが出る。
  await page.getByRole("combobox", { name: "コンポーネントを切り替える" }).selectOption("etcd");
  await expect(page).toHaveURL(/\/components\/etcd\/code$/);
  await expect(page.getByRole("heading", { level: 1, name: "etcd" })).toBeVisible();
  await expect(page.getByRole("list", { name: /の中身$/ }).getByRole("link", { name: "server/" })).toBeVisible();
  await page.getByRole("textbox", { name: "パスで開く" }).fill("server/etcdserver/v3_server.go");
  await page.getByRole("button", { name: "開く", exact: true }).click();
  await expect(sourcePane(page)).toContainText("package etcdserver");
  // ないファイルを開いたときの 404 は、ブラウザがコンソールに出すので除く。
  expect(errors.filter((e) => !e.includes("404"))).toEqual([]);
});

test("[92] ソースコードの行から、その行を観測する定義を書き始める", async ({ page }) => {
  const errors = collectErrors(page);
  const line = syncDeploymentLine + 1;
  await page.goto(codeUrl(kcm, controllerFile, line));
  await expect(sourceLine(sourcePane(page), line)).toHaveAttribute("aria-current", "true");
  await lineDetails(page, line).getByRole("link", { name: "この行を観測する箇所に足す" }).click();
  await expect(page).toHaveURL(new RegExp(`/components/${kcm}/probes\\?`));
  const form = page.getByRole("form", { name: "観測する箇所を足す" });
  await expect(form.getByLabel("ファイル", { exact: true })).toHaveValue(controllerFile);
  await expect(form.getByLabel("行", { exact: true })).toHaveValue(String(line));
  // 行を含む関数の名前も、そのまま足せる形で入っている。
  await expect(form.getByLabel("関数", { exact: true })).toHaveValue(syncDeploymentFn);
  expect(errors).toEqual([]);
});

test("[186] 書き換えを取り消すと、元のソースに戻り、ビルドは始まらない", async ({ page, request }) => {
  const errors = collectErrors(page);
  const name = testName("discard");
  created.push(name);
  const trace = await submitAndWait(request, name);
  const step = await firstStepOf(request, trace.id, "kcm-deployment-sync");
  await page.goto(`/traces/${encodeURIComponent(trace.id)}/read/${encodeURIComponent(step.id)}`);
  const center = readCenter(page);
  const signature = /syncDeployment\(ctx\scontext\.Context,\skey\sstring\)\serror\s\{/;
  await expect(editorLines(center)).toContainText(signature);

  await center.getByRole("switch", { name: "ソースを書き換える" }).check();
  await editorLines(center).locator(".view-line").filter({ hasText: signature }).first().click();
  await page.keyboard.press("End");
  await page.keyboard.press("Enter");
  await page.keyboard.insertText("// check9 discard me");
  await expect(editorLines(center)).toContainText(/check9\sdiscard\sme/);
  const edit = center.getByRole("group", { name: "書き換え" });
  await edit.getByRole("button", { name: "書き換えを取り消す" }).click();
  await expect(edit).toHaveCount(0);
  await expect(editorLines(center)).toContainText(signature);
  await expect(editorLines(center)).not.toContainText(/check9\sdiscard\sme/);

  // 続けてもう一度書き換えられる。
  await editorLines(center).locator(".view-line").filter({ hasText: signature }).first().click();
  await page.keyboard.press("End");
  await page.keyboard.press("Enter");
  await expect(edit).toBeVisible();
  await edit.getByRole("button", { name: "書き換えを取り消す" }).click();
  await expect(edit).toHaveCount(0);
  await expect(center.getByRole("status")).toHaveCount(0);
  expect(errors).toEqual([]);
});
