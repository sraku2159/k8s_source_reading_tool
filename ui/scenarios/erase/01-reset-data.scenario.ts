// etcd のデータを消すシナリオ。前からあるオブジェクトもすべて消えるので、KAIDOKU_ERASE_DATA=1 を指定したときだけ動く
// （playwright.scenarios.config.ts）。流す前にバックアップを取る。
import { expect, test } from "@playwright/test";
import { submit, waitForTrace } from "../support/api";
import { ensureClusterRunning } from "../support/cluster";
import { clickClusterButton } from "../support/component";
import { deleteDeployments } from "../support/detail";
import { components, startTimeoutMs } from "../support/env";
import { cleanupKubeconfig, kubectl } from "../support/kubectl";
import { deployment } from "../support/manifests";
import { collectErrors, componentState, openOverview, testName } from "../support/page";

/** このファイルで作った Deployment。各テストのあとに消す。 */
const created: string[] = [];

test.beforeEach(async ({ request }) => {
  await ensureClusterRunning(request);
});

test.afterEach(async ({ request }) => {
  // 初期化の前に失敗すると、送った Deployment が残る。停止したまま失敗することもあるので、起動してから消す。
  await ensureClusterRunning(request);
  deleteDeployments(created.splice(0));
});

test.afterAll(() => {
  cleanupKubeconfig();
});

/** default にある Deployment の名前（deployment.apps/<名前>）。 */
const deploymentNames = () =>
  kubectl(["get", "deployments", "-n", "default", "-o", "name"])
    .split("\n")
    .filter((l) => l !== "");

test("[39] クラスタを停止し、etcd のデータを初期化してから起動する", async ({ page, request }) => {
  test.setTimeout(3 * startTimeoutMs);
  const errors = collectErrors(page);
  const name = testName("reset");
  created.push(name);
  await submit(request, "create", deployment(name, 1));
  await waitForTrace(request, name);
  expect(deploymentNames()).toContain(`deployment.apps/${name}`);

  await openOverview(page);
  await clickClusterButton(page, "クラスタを停止");
  for (const c of components) {
    await expect(componentState(page, c)).toHaveText("停止", { timeout: startTimeoutMs });
  }
  await clickClusterButton(page, "データを初期化");
  // 初期化は裏で進む。終わるまでは起動を受け付けないので、起動のボタンは受け付けられるまで押し直す。
  await clickClusterButton(page, "クラスタを起動");
  await expect(page.getByLabel("手順の失敗")).toHaveCount(0);
  for (const c of components) {
    await expect(componentState(page, c)).toHaveText("起動中", { timeout: startTimeoutMs });
  }
  // 作成済みのオブジェクトが消えた、空の状態で起動している。
  expect(deploymentNames()).toEqual([]);
  expect(errors).toEqual([]);
});
