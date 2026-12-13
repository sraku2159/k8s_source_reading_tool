// 詳しく記録する関数を指定する・深さを変える・外す（#373）を、実際のブラウザで確かめる。
import { expect, test } from "@playwright/test";
import { collectErrors, openAt } from "./support";

const syncDeployment = "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment";
const short = "deployment.(*DeploymentController).syncDeployment";

test("関数を指定し、深さを変えて、外せる", async ({ page }) => {
  const errors = collectErrors(page);
  await openAt(page, "/detailed-functions");
  await expect(page.getByText("まだ指定していません。")).toBeVisible();
  const form = page.getByRole("form", { name: "詳しく記録する関数を指定する" });
  await form.getByRole("combobox", { name: "コンポーネント" }).selectOption("kube-controller-manager");
  await expect(form.getByRole("combobox", { name: "深さ" })).toHaveValue("2");
  await form.getByRole("textbox").fill(syncDeployment);
  await form.getByRole("button", { name: "指定する" }).click();

  const item = page.getByRole("listitem", { name: `kube-controller-manager の ${short}` });
  await expect(item).toBeVisible();
  await expect(page.getByRole("status")).toHaveText(`${short} を深さ 2 で指定しました。`);
  await expect(form.getByRole("textbox")).toHaveValue("");

  await item.getByRole("combobox", { name: `${short} の深さ` }).selectOption("4");
  await expect(page.getByText(`${short} の深さを 4 にしました。`)).toBeVisible();

  await item.getByRole("button", { name: `${short} を外す` }).click();
  await expect(page.getByText("まだ指定していません。")).toBeVisible();
  expect(errors).toEqual([]);
});

test("スタックの関数から開くと、コンポーネントと関数が入っている", async ({ page }) => {
  const params = new URLSearchParams({ component: "kube-controller-manager", function: syncDeployment });
  await openAt(page, `/detailed-functions?${params.toString()}`);
  const form = page.getByRole("form", { name: "詳しく記録する関数を指定する" });
  await expect(form.getByRole("textbox")).toHaveValue(syncDeployment);
  await expect(form.getByRole("combobox", { name: "コンポーネント" })).toHaveValue("kube-controller-manager");
  await form.getByRole("button", { name: "指定する" }).click();
  await expect(page.getByRole("listitem", { name: `kube-controller-manager の ${short}` })).toBeVisible();
});
