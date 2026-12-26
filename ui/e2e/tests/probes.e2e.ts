// 観測する箇所を足す・外す・戻す（#399）を、実際のブラウザで確かめる。
import { expect, test } from "@playwright/test";
import { collectErrors, openAt } from "./support";

const probesPage = "/components/kube-controller-manager/probes";

test("組み込みの観測する箇所を外して戻せる", async ({ page }) => {
  const errors = collectErrors(page);
  await openAt(page, probesPage);
  const item = page.getByRole("listitem", { name: "kcm-replicaset-sync" });
  await expect(item).toContainText("（組み込み）");

  await item.getByRole("button", { name: "kcm-replicaset-sync を外す" }).click();
  await expect(page.getByRole("status")).toHaveText("kcm-replicaset-sync を外しました。");
  await expect(item).toContainText("（組み込み、外している）");

  await item.getByRole("button", { name: "kcm-replicaset-sync を戻す" }).click();
  await expect(item.getByRole("button", { name: "kcm-replicaset-sync を外す" })).toBeVisible();
  expect(errors).toEqual([]);
});

test("組み込みのものをコピーして、ID とステップの種類を変えて足し、足したものを外せる", async ({ page }) => {
  const errors = collectErrors(page);
  await openAt(page, probesPage);
  await page.getByRole("button", { name: "kcm-deployment-sync をコピーして足す" }).click();
  const form = page.getByRole("form", { name: "観測する箇所を足す" });
  await expect(form.getByRole("textbox", { name: "ID" })).toHaveValue("kcm-deployment-sync");
  await form.getByRole("textbox", { name: "ID" }).fill("manual-sync");
  await form.getByRole("textbox", { name: "ステップの種類" }).fill("manual-check");
  await form.getByRole("button", { name: "足す" }).click();

  await expect(page.getByRole("status")).toHaveText("manual-sync を足しました。");
  const added = page.getByRole("listitem", { name: "manual-sync" });
  await expect(added).toContainText("（足したもの）");
  await expect(added).toContainText("ステップの種類 manual-check");

  await added.getByRole("button", { name: "manual-sync を外す" }).click();
  await expect(added).toHaveCount(0);
  expect(errors).toEqual([]);
});

test("関数の中の行を、条件と取り出す値つきで足せる", async ({ page }) => {
  await openAt(page, `${probesPage}?file=pkg/controller/deployment/sync.go&line=42`);
  const form = page.getByRole("form", { name: "観測する箇所を足す" });
  await expect(form.getByRole("radio", { name: "関数の中の行" })).toBeChecked();
  await form.getByRole("textbox", { name: "ID" }).fill("my-line");
  await form
    .getByRole("textbox", { name: "関数" })
    .fill("k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment");
  await form.getByRole("textbox", { name: "条件" }).fill('key != ""');
  await form.getByRole("textbox", { name: "ステップの種類" }).fill("controller-sync");
  await form.getByRole("textbox", { name: "取り出す値 1 の名前" }).fill("key");
  await form.getByRole("textbox", { name: "取り出す値 1 の式" }).fill("key");
  await form.getByRole("button", { name: "取り出す値を増やす" }).click();
  await form.getByRole("textbox", { name: "取り出す値 2 の名前" }).fill("namespace");
  await form.getByRole("textbox", { name: "取り出す値 2 の式" }).fill("d.Namespace");
  await form.getByRole("button", { name: "足す" }).click();

  const added = page.getByRole("listitem", { name: "my-line" });
  await expect(added).toContainText("pkg/controller/deployment/sync.go の 42 行目");
  await expect(form.getByRole("textbox", { name: "ID" })).toHaveValue("");
});

test("足りない項目は送る前に知らせる", async ({ page }) => {
  await openAt(page, probesPage);
  const form = page.getByRole("form", { name: "観測する箇所を足す" });
  await form.getByRole("textbox", { name: "ID" }).fill("p");
  await form.getByRole("textbox", { name: "関数" }).fill("main.main");
  await form.getByRole("button", { name: "足す" }).click();
  await expect(form.getByRole("alert", { name: "定義のエラー" })).toHaveText(
    "ステップの種類を入れてください（例: controller-sync）",
  );
});

test("まだビルドしていないコンポーネントでは、その旨を出す", async ({ page }) => {
  await openAt(page, "/components/kube-scheduler/probes");
  await expect(page.getByRole("alert")).toContainText("このコンポーネントはまだビルドしていないか");
});
