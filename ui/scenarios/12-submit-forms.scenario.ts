// 送信のページのうち、02-submit.scenario.ts にない操作を、本物の kaidoku-dev で確かめる。フォームでの構造の変更、読めない YAML、
// scale を使えない種類、記録を途中で止めること、横の説明のパネル。名前の頭の [番号] は、画面と操作の一覧の番号。
import { expect, test, type Page } from "@playwright/test";
import { cleanUpStep } from "./support/api";
import { collectErrors, expectOriginalOnOpen, testName } from "./support/page";
import {
  addField,
  chooseOperation,
  deleteDeployments,
  editorLines,
  formField,
  getObject,
  manifestForm,
  openFieldList,
  openKind,
  openKindList,
  openSendStep,
  pressSubmit,
  replaceEditorLine,
} from "./support/submit";
import { goplsTimeoutMs } from "./support/source";
import { recording, submitWithoutRecording, waitFinished, waitIdle } from "./support/trace";
import { deployment } from "./support/manifests";

const deploymentKind = "apps/v1 Deployment";

/** このファイルで作った Deployment。各テストのあとに消す。 */
const created: string[] = [];

test.afterEach(async ({ request }) => {
  // 記録の途中に消すと、その記録に入るので、記録が終わってから消す。
  await cleanUpStep(() => waitIdle(request));
  deleteDeployments(created.splice(0));
});

/** Deployment のテンプレートの名前とラベルを name に変える。 */
async function nameDeployment(page: Page, name: string): Promise<void> {
  await formField(page, "metadata.name").fill(name);
  await formField(page, "spec.selector.matchLabels.app").fill(name);
  await formField(page, "spec.template.metadata.labels.app").fill(name);
}

test("[110] フォームで、要素を足し、フィールドを消し、キーを足して送る", async ({ page, request }) => {
  const errors = collectErrors(page);
  const name = testName("form-edit");
  await waitIdle(request);
  await openKind(page, deploymentKind);
  await nameDeployment(page, name);
  const form = manifestForm(page);
  const button = (label: string) => form.getByRole("button", { name: label, exact: true });

  // 配列に要素を足し、足した要素に名前と image を入れる。
  await formField(page, "spec.template.spec.containers[0].image").fill("registry.k8s.io/pause:3.10");
  await button("spec.template.spec.containers に要素を足す").click();
  const second = "spec.template.spec.containers[1]";
  await formField(page, `${second}.name`).fill("side");
  await addField(page, second, "image");
  await formField(page, `${second}.image`).fill("registry.k8s.io/pause:3.9");

  // キーを足す。同じキーは足せない。
  const labels = "spec.template.metadata.labels";
  const newKey = form.getByLabel(`${labels} に足すキー`, { exact: true });
  await newKey.fill("app");
  await expect(button(`${labels} にキーを足す`)).toBeDisabled();
  await newKey.fill("tier");
  await button(`${labels} にキーを足す`).click();
  await formField(page, `${labels}.tier`).fill("front");

  // フィールドを消す。消すと、kube-apiserver のデフォルト値（1）になる。
  await button("spec.replicas を消す").click();
  await expect(formField(page, "spec.replicas")).toHaveCount(0);
  await expect(editorLines(page)).not.toContainText("replicas:");

  await chooseOperation(page, "作成");
  created.push(name);
  await pressSubmit(page, "作成");

  const spec = getObject("deployment", name).spec as {
    replicas?: number;
    template: { metadata: { labels: Record<string, string> }; spec: { containers: { name: string; image: string }[] } };
  };
  expect(spec.replicas).toBe(1);
  expect(spec.template.metadata.labels).toEqual({ app: name, tier: "front" });
  expect(spec.template.spec.containers.map((c) => c.image)).toEqual([
    "registry.k8s.io/pause:3.10",
    "registry.k8s.io/pause:3.9",
  ]);
  expect(spec.template.spec.containers[1].name).toBe("side");
  expect(errors).toEqual([]);
});

test("説明を読みながら、種類とフィールドを選ぶ", async ({ page }) => {
  const errors = collectErrors(page);
  await page.goto("/submit");
  const kinds = await openKindList(page);
  // 説明はクラスタの OpenAPI の文。説明に含まれる語で探せる。
  await expect(kinds.getByRole("option", { name: deploymentKind, exact: true })).toContainText(
    "Deployment enables declarative updates for Pods and ReplicaSets.",
  );
  await page.getByRole("combobox", { name: "種類を探す" }).fill("declarative updates replicasets");
  await expect(kinds.getByRole("option")).toHaveCount(1);
  await page.keyboard.press("Enter");
  await expect(formField(page, "metadata.name")).toBeVisible();
  // YAML に書いてあるフィールドの説明は、ホバーしなくても読める。
  await expect(manifestForm(page).getByText(/^Number of desired pods/)).toBeVisible();

  const podSpec = "spec.template.spec";
  const fields = await openFieldList(page, podSpec);
  expect(await fields.getByRole("option").count()).toBeGreaterThan(20);
  await page.getByRole("combobox", { name: "足すフィールドを探す" }).fill("hosts file");
  await expect(fields.getByRole("option", { name: "hostAliases", exact: true })).toBeVisible();
  await page.keyboard.press("Enter");
  await expect(fields).toHaveCount(0);
  await expect(editorLines(page)).toContainText("hostAliases");
  expect(errors).toEqual([]);
});

test("[111] YAML を読めないあいだはフォームに理由を出し、直すと同期する", async ({ page }) => {
  const errors = collectErrors(page);
  await openKind(page, deploymentKind);
  const notice = manifestForm(page)
    .getByRole("status")
    .filter({ hasText: "YAML を読めないので、フォームと同期できません" });
  await expect(notice).toHaveCount(0);

  // 「{」だけだと、エディタが「}」を自動で足して読める YAML（replicas: {}）になる。1行に「:」が2つあると、読めない。
  await replaceEditorLine(page, /^\s*replicas:\s*\d+$/, "replicas: 3: 4");
  await expect(notice).toBeVisible();
  await expect(notice).toContainText(/\d+行目の近く: .+YAML を直すと同期します/);
  await expectOriginalOnOpen(notice, "at line");
  await expect(formField(page, "metadata.name")).toHaveCount(0);
  // 読めない YAML は送れないので、「次へ」を押せなくして理由を出す。
  const next = page.getByRole("button", { name: "次へ", exact: true });
  const reason = page.getByRole("note", { name: "次へ進めない理由" });
  await expect(next).toBeDisabled();
  await expect(reason).toContainText("YAML の書き方が正しくないので、送れません");
  await expectOriginalOnOpen(reason, "at line");

  await replaceEditorLine(page, /^\s*replicas:/, "replicas: 4");
  await expect(notice).toHaveCount(0);
  await expect(formField(page, "spec.replicas")).toHaveValue("4");
  await expect(reason).toHaveCount(0);
  await expect(next).toBeEnabled();
  expect(errors).toEqual([]);
});

test("[117] scale を使えない種類では、フォームの代わりに理由を出す", async ({ page }) => {
  const errors = collectErrors(page);
  await openKind(page, "v1 ConfigMap");
  await openSendStep(page);
  await expect(
    page.getByText("replicas の数の変更（scale）は使えません。この種類には spec.replicas がありません。"),
  ).toBeVisible();
  await expect(page.getByRole("form", { name: "replicas の数を変える" })).toHaveCount(0);
  expect(errors).toEqual([]);
});

test("[122] 送信のページの「記録を止める」で、記録がすぐに終わる", async ({ page, request }) => {
  const errors = collectErrors(page);
  const name = testName("stop-recording");
  await waitIdle(request);
  await openKind(page, deploymentKind);
  await nameDeployment(page, name);
  await chooseOperation(page, "作成");
  created.push(name);
  await pressSubmit(page, "作成");
  const { traceId = "" } = await recording(request);
  expect(traceId, "送信の直後は記録の途中").not.toBe("");

  await page.getByLabel("記録の状態").getByRole("button", { name: "記録を止める" }).click();
  const end = page.getByLabel("記録が終わった理由");
  await expect(end).toContainText(`トレース ${traceId}`);
  await expect(end).toContainText("記録を終える操作をしたか");
  expect((await recording(request)).recording ?? false).toBe(false);
  // 止めたトレースも、最後まで保存する。
  await waitFinished(request, traceId);
  expect(errors).toEqual([]);
});

test("[127][128][129] 横のパネルの、概要、定義、フィールド、関連", async ({ page }) => {
  const errors = collectErrors(page);
  await openKind(page, deploymentKind);
  const tabs = page.getByRole("tablist", { name: "apps/v1 Deployment の説明" });
  const panel = page.getByRole("tabpanel");
  await expect(panel).toContainText("Deployment enables declarative updates for Pods and ReplicaSets.");

  await tabs.getByRole("tab", { name: "フィールド" }).click();
  // 子のフィールドは、親を開くまで出さない（全部を並べると長いため）。行には名前だけを出し、パスは読み上げの名前にする。
  const spec = panel.getByRole("listitem", { name: "spec", exact: true });
  const replicas = spec.getByRole("listitem", { name: "spec.replicas", exact: true });
  await expect(spec).toBeVisible();
  await expect(replicas).toHaveCount(0);
  await spec.getByRole("button", { name: "spec の子のフィールド", exact: true }).click();
  await expect(replicas).toContainText("replicas");
  await expect(replicas).toContainText("integer");

  await tabs.getByRole("tab", { name: "関連" }).click();
  // 種類の informer を取り出している箇所。Deployment は deployment controller で使う。
  await expect(panel.getByRole("region", { name: /controller/ }).first()).toBeVisible({ timeout: goplsTimeoutMs });
  await expect(panel.getByRole("link").first()).toHaveAttribute("href", /\/components\/kube-apiserver\/code\?/);

  await tabs.getByRole("tab", { name: "定義" }).click();
  const definition = panel.getByRole("link", { name: /k8s\.io\/api\/apps\/v1\/types\.go:\d+/ });
  await expect(definition).toBeVisible({ timeout: 60_000 });
  await definition.click();
  await expect(page).toHaveURL(/\/components\/kube-apiserver\/code\?/);
  expect(errors).toEqual([]);
});

test("[130][131] 横のパネルの使い方で、残りのページを出し、本文のリンクをたどって戻る", async ({ page }) => {
  const errors = collectErrors(page);
  await openKind(page, deploymentKind);
  await page.getByRole("tablist", { name: "apps/v1 Deployment の説明" }).getByRole("tab", { name: "使い方" }).click();
  const panel = page.getByRole("tabpanel");
  const pages = panel.getByRole("listitem");
  // 初めてのときは docs を取ってくるので、長く待つ。
  await expect(pages.first()).toBeVisible({ timeout: 5 * 60_000 });
  expect(await pages.count()).toBe(20);

  // 残りを出す。
  await panel.getByRole("button", { name: /^次の \d+ ページを出す/ }).click();
  await expect.poll(() => pages.count()).toBeGreaterThan(20);

  // 本文と、GitHub で開くリンク。
  await panel.getByRole("button", { name: "Deployments を開く", exact: true }).click();
  const github = panel.getByRole("link", { name: "GitHub でこのファイルを開く" });
  await expect(github).toHaveAttribute("href", /^https:\/\/github\.com\/kubernetes\/website\/blob\/.+deployment\.md$/);
  await expect(panel).toContainText("concepts/workloads/controllers/deployment.md");

  // 本文の中の、docs のほかのページへのリンクは、このパネルの中で開く。前のページと一覧に戻れる。
  await panel.getByRole("button", { name: "StatefulSet", exact: true }).first().click();
  await expect(panel).toContainText("concepts/workloads/controllers/statefulset.md");
  await panel.getByRole("button", { name: "前に開いたページに戻る" }).click();
  await expect(panel).toContainText("concepts/workloads/controllers/deployment.md");
  await panel.getByRole("button", { name: "一覧に戻る" }).click();
  await expect(pages.first()).toBeVisible();
  expect(errors).toEqual([]);
});

test("[113] 更新で、kubectl で作ったものと同じ名前の Deployment を書き換える", async ({ page, request }) => {
  const errors = collectErrors(page);
  const name = testName("update");
  await waitIdle(request);
  created.push(name);
  await submitWithoutRecording(request, "create", deployment(name, 1));
  await openKind(page, deploymentKind);
  await nameDeployment(page, name);
  await formField(page, "spec.replicas").fill("2");
  await formField(page, "spec.template.spec.containers[0].name").fill("main");
  await chooseOperation(page, "更新");
  await pressSubmit(page, "更新");
  expect((getObject("deployment", name).spec as { replicas?: number }).replicas).toBe(2);
  expect(errors).toEqual([]);
});
