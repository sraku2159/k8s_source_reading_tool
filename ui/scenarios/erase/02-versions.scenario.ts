// etcd と Kubernetes 全体のバージョンを変えて起動するシナリオ。新しいバージョンで開いた etcd のデータは、前のバージョンでは開けなくなる
// ことがあるので、終わりにデータを消して元のバージョンで起動する。KAIDOKU_ERASE_DATA=1 を指定したときだけ動く。
import { expect, test, type Page } from "@playwright/test";
import { cleanUpStep, submit, waitForTrace } from "../support/api";
import { ensureClusterRunning, waitRunning } from "../support/cluster";
import { definitionOf, expectFlagsListed, listSources } from "../support/component";
import { startTimeoutMs } from "../support/env";
import { cleanupKubeconfig } from "../support/kubectl";
import { deployment } from "../support/manifests";
import { collectErrors, openOverview, testName } from "../support/page";
import {
  diskVersions,
  removeNewVersions,
  runningKubernetes,
  startWith,
  type SourceSpecJson,
} from "../support/versions";

/** 変えた先の Kubernetes のバージョン（受入条件の行にあるもの）。 */
const nextVersion = "v1.37.0";

let known = new Set<string>();
let original: SourceSpecJson = {};

test.beforeEach(async ({ request }) => {
  test.setTimeout(3 * startTimeoutMs);
  await ensureClusterRunning(request);
  known = new Set((await diskVersions(request)).map((v) => v.commit));
  original = await runningKubernetes(request);
});

test.afterEach(async ({ request }) => {
  await cleanUpStep(() => startWith(request, { pins: { kubernetes: original }, resetData: true }));
  await removeNewVersions(request, known);
});

test.afterAll(() => {
  cleanupKubeconfig();
});

const controls = (page: Page) => page.getByRole("region", { name: "クラスタの操作" });

/** 「クラスタを起動」を押し、確認を通して起動する。 */
async function confirmStart(page: Page): Promise<void> {
  await controls(page).getByRole("button", { name: "クラスタを起動", exact: true }).click();
  const dialog = page.getByRole("dialog", { name: "起動の前の確認" });
  await dialog.getByRole("button", { name: "この内容で起動" }).click();
  await expect(dialog).toBeHidden();
}

test("[76] etcd の参照先の決め方を「指定」にし、別のタグを書いて起動する", async ({ page, request }) => {
  const errors = collectErrors(page);
  const expected = (await listSources(request)).get("etcd")?.dependency?.expected?.ref ?? "";
  const [, line = "", patch = ""] = /^(v\d+\.\d+)\.(\d+)$/.exec(expected) ?? [];
  expect(patch, `依存の情報の etcd: ${expected}`).not.toBe("");
  const other = `${line}.${Number(patch) > 0 ? Number(patch) - 1 : Number(patch) + 1}`;

  await openOverview(page);
  await controls(page).getByRole("button", { name: "コンポーネントごとに変える" }).click();
  await controls(page).getByRole("combobox", { name: "etcd のバージョン" }).fill(other);
  await page.keyboard.press("Escape");
  await confirmStart(page);
  await waitRunning(request);

  await page.goto("/components/etcd/source");
  const region = page.getByRole("region", { name: "参照先" });
  await expect(definitionOf(region, "決め方")).toHaveText("指定（このコンポーネントだけ）");
  await expect(definitionOf(region, "参照先")).toHaveText(`https://github.com/etcd-io/etcd ${other}`);
  await expect(page.getByLabel("依存の情報との違い")).toHaveText(
    `依存の情報では https://github.com/etcd-io/etcd ${expected} ですが、https://github.com/etcd-io/etcd ${other} を使っています。`,
  );
  expect(errors).toEqual([]);
});

test("Kubernetes の参照先を v1.37.0 に変えて起動し、etcd のバージョンの根拠と、設定値の一覧を開く", async ({
  page,
  request,
}) => {
  const errors = collectErrors(page);
  await openOverview(page);
  const version = controls(page).getByRole("combobox", { name: "Kubernetes のバージョン" });
  await expect(version).toBeEnabled();
  await version.fill(nextVersion);
  await page.keyboard.press("Escape");
  await confirmStart(page);
  await waitRunning(request);

  // etcd は、v1.37.0 の build/dependencies.yaml に書かれたバージョンに従う。
  const sources = await listSources(request);
  const apiserver = sources.get("kube-apiserver")?.build?.resolved;
  expect(apiserver?.spec?.ref).toBe(nextVersion);
  const dep = sources.get("etcd")?.dependency;
  expect(dep?.fromCommit).toBe(apiserver?.commit);
  await page.goto("/components/etcd/source");
  const region = page.getByRole("region", { name: "参照先" });
  await expect(definitionOf(region, "決め方")).toHaveText("依存に従う");
  await expect(definitionOf(region, "参照先")).toHaveText(
    `https://github.com/etcd-io/etcd v${dep?.version?.version ?? ""}`,
  );
  await expect(page.getByLabel("根拠", { exact: true })).toContainText(apiserver?.commit ?? "");

  await expectFlagsListed(page, request);

  // このバージョンでも、送ったものを記録できる。
  const name = testName("next-version");
  await submit(request, "create", deployment(name, 1));
  await waitForTrace(request, name);
  expect(errors).toEqual([]);
});
