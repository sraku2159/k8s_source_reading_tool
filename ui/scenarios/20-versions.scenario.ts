// 参照先（タグ、ブランチ、コミット、別のリポジトリ、手元の作業ツリー）を変えて起動するシナリオ。全体を変えると5つともビルドし直して
// 長くかかり、etcd のデータも別のバージョンで開くことになるので、kube-controller-manager か etcd だけを変える。etcd は、同じ
// バージョンのソースに1行足すだけにする（データは開ける）。終わったら前の参照先で起動し直し、増えたソースを消す。
import { expect, test, type APIRequestContext, type Page } from "@playwright/test";
import { cleanUpStep } from "./support/api";
import { ensureClusterRunning, waitRunning } from "./support/cluster";
import { definitionOf, listSources, openSettings, rebuildOnPage } from "./support/component";
import { deleteDeployments, submitAndWait, waitNoRecording } from "./support/detail";
import { startTimeoutMs } from "./support/env";
import { cleanupKubeconfig } from "./support/kubectl";
import { collectErrors, openOverview, testName } from "./support/page";
import {
  addLine,
  diskVersions,
  makeFork,
  makeWorkingTree,
  removeNewVersions,
  runningKubernetes,
  startWith,
  type MadeDir,
  type SourceSpecJson,
} from "./support/versions";

const kcm = "kube-controller-manager";
const etcd = "etcd";

/** このファイルで作った Deployment、ディレクトリ、前からあったソース、元の参照先。各テストのあとに片付ける。 */
const created: string[] = [];
const dirs: MadeDir[] = [];
let known = new Set<string>();
let original: SourceSpecJson = {};

test.beforeEach(async ({ request }) => {
  test.setTimeout(2 * startTimeoutMs);
  await ensureClusterRunning(request);
  await waitNoRecording(request);
  known = new Set((await diskVersions(request)).map((v) => v.commit));
  original = await runningKubernetes(request);
});

test.afterEach(async ({ request }) => {
  await cleanUpStep(() => waitNoRecording(request));
  const made = dirs.splice(0);
  await cleanUpStep(async () => {
    const changed = [...(await listSources(request)).values()].some((s) => s.rule === "component-pinned");
    if (changed) {
      await startWith(request, { pins: { kubernetes: original } });
    }
    // 元の参照先に戻せなかったときは、コンポーネントがまだこのディレクトリを使っているので残す。
    for (const d of made) {
      d.remove();
    }
  });
  await cleanUpStep(() => removeNewVersions(request, known));
});

test.afterAll(() => {
  deleteDeployments(created);
  cleanupKubeconfig();
});

function newName(what: string): string {
  const name = testName(what);
  created.push(name);
  return name;
}

/** 全体図で component だけを ref にし（空なら全体にそろえ）、確認を通して起動して、動くまで待つ。 */
async function startOnly(page: Page, request: APIRequestContext, component: string, ref: string): Promise<void> {
  await openOverview(page);
  const controls = page.getByRole("region", { name: "クラスタの操作" });
  const input = controls.getByRole("combobox", { name: `${component} のバージョン` });
  // 読み終わると「すべて…」か「<名前> は…」が出る。入力は、押すまで出ないことがある。
  await expect(controls.getByLabel("別のバージョンにするコンポーネント")).toBeVisible();
  if (!(await input.isVisible())) {
    await controls.getByRole("button", { name: "コンポーネントごとに変える" }).click();
  }
  await input.fill(ref);
  await page.keyboard.press("Escape");
  await controls.getByRole("button", { name: "クラスタを起動", exact: true }).click();
  const dialog = page.getByRole("dialog", { name: "起動の前の確認" });
  const row = dialog.getByRole("region", { name: "ビルドと起動", exact: true }).getByRole("row");
  if (ref !== "") {
    await expect(row.filter({ hasText: component })).toContainText(ref, { timeout: 60_000 });
    // 前のバージョンにない起動オプションは外して起動する。
    await dialog.getByRole("radio", { name: "合わせて起動" }).check();
  }
  await dialog.getByRole("button", { name: "この内容で起動" }).click();
  await expect(dialog).toBeHidden();
  await waitRunning(request);
}

/** component の「参照先」のページの、決め方、参照先、コミット。 */
async function sourceFacts(page: Page, component: string) {
  await page.goto(`/components/${component}/source`);
  const region = page.getByRole("region", { name: "参照先" });
  await expect(definitionOf(region, "コミット")).not.toBeEmpty();
  return {
    rule: definitionOf(region, "決め方"),
    spec: definitionOf(region, "参照先"),
    commit: definitionOf(region, "コミット"),
  };
}

test("[235] 設定で参照先を別のリポジトリ、ブランチ、タグ、コミットに変えて起動し、使わなくなったソースを画面で消す", async ({
  page,
  request,
}) => {
  test.setTimeout(3 * startTimeoutMs);
  const errors = collectErrors(page);
  const [, major = "", minor = ""] = /^v(\d+)\.(\d+)\./.exec(original.ref ?? "") ?? [];
  expect(minor, `いまの参照先: ${original.ref}`).not.toBe("");
  const before = await listSources(request);

  // 公式の範囲（kube-controller-manager は kube-apiserver の1つ前まで）に入るタグ、いまのバージョンのブランチ、コミット。
  let commit = "";
  for (const ref of [`v${major}.${Number(minor) - 1}.0`, `release-${major}.${minor}`, ""]) {
    const wanted = ref || commit;
    await startOnly(page, request, kcm, wanted);
    const built = (await listSources(request)).get(kcm)?.build?.resolved;
    expect(built?.spec?.ref).toBe(wanted);
    commit = built?.commit ?? "";
    expect(commit).toMatch(/^[0-9a-f]{40}$/);
    const shown = await sourceFacts(page, kcm);
    await expect(shown.rule).toHaveText("指定（このコンポーネントだけ）");
    await expect(shown.spec).toHaveText(`https://github.com/kubernetes/kubernetes ${wanted}`);
    await expect(shown.commit).toContainText(commit);
    // ほかのコンポーネントは、前と同じコミットのまま。
    const after = await listSources(request);
    for (const [name, source] of before) {
      if (name !== kcm) {
        expect(after.get(name)?.build?.resolved?.commit, name).toBe(source.build?.resolved?.commit);
      }
    }
    await submitAndWait(request, newName("other-version"));
  }

  // 別のリポジトリ。画面には場所の入力がないので、API で起動する。
  const fork = await makeFork(request, "kube-apiserver");
  dirs.push(fork);
  await startWith(request, {
    pins: { kubernetes: original },
    componentPins: { [kcm]: { location: fork.dir, ref: fork.branch } },
  });
  const shown = await sourceFacts(page, kcm);
  await expect(shown.spec).toHaveText(`${fork.dir} ${fork.branch}`);
  await expect(shown.commit).toContainText(fork.commit);
  await submitAndWait(request, newName("fork"));

  // 指定を消して起動すると、Kubernetes のバージョンに戻る。
  await startOnly(page, request, kcm, "");
  expect((await listSources(request)).get(kcm)?.build?.resolved?.commit).toBe(before.get(kcm)?.build?.resolved?.commit);

  // [235] 使わなくなった別のリポジトリのソースを、ディスクのページで選んで消す。
  await page.goto("/disk");
  const table = page.getByRole("table", { name: "バージョンごとの使用量" });
  await expect(table).toBeVisible({ timeout: 5 * 60_000 });
  await table.getByRole("checkbox", { name: new RegExp(`kubernetes .*${fork.commit.slice(0, 12)}.* を消す$`) }).check();
  const panel = page.getByRole("region", { name: "消えるもの" });
  await expect(panel.getByRole("list", { name: "消えるものの一覧" }).getByRole("listitem")).toHaveCount(1);
  await panel.getByRole("checkbox", { name: "取り出したソースも消す" }).check();
  await panel.getByRole("button", { name: "消す", exact: true }).click();
  await expect(panel.getByLabel("削除の確認")).toContainText("1 件を消します。");
  await panel.getByRole("button", { name: "消してよい" }).click();
  await expect(panel.getByRole("status")).toContainText("消しました", { timeout: 5 * 60_000 });
  const left = (await diskVersions(request)).map((v) => v.commit);
  expect(left).not.toContain(fork.commit);
  expect(left).toContain(before.get(kcm)?.build?.resolved?.commit);
  expect(errors).toEqual([]);
});

for (const { title, component, file, after, line } of [
  {
    title: "手元のソースコードにログを出す行を1行追加し、ビルドし直す",
    component: kcm,
    file: "pkg/controller/deployment/deployment_controller.go",
    after: "func (dc *DeploymentController) syncDeployment(ctx context.Context, key string) error {",
    line: (word: string) => `klog.InfoS("${word}")`,
  },
  {
    title: "手元の etcd のソースコードにログを出す行を1行追加し、etcd をビルドし直す",
    component: etcd,
    file: "server/etcdmain/etcd.go",
    after: "func startEtcdOrProxyV2(args []string) {",
    line: (word: string) => `println("${word}")`,
  },
]) {
  test(title, async ({ page, request }) => {
    const errors = collectErrors(page);
    // 手元の作業ツリー。画面には作業ツリーの入力がないので、API で起動する。
    const tree = await makeWorkingTree(request, component);
    dirs.push(tree);
    await startWith(request, {
      pins: { kubernetes: original },
      componentPins: { [component]: { location: tree.dir, workingTree: true } },
    });
    const shown = await sourceFacts(page, component);
    await expect(shown.spec).toHaveText(`${tree.dir} 手元の作業ツリー`);
    await expect(shown.commit).toContainText(tree.commit);

    // 1行足して、画面でビルドし直すと、足した行が動く。
    const word = testName("working-tree");
    addLine(tree.dir, file, after, line(word));
    await rebuildOnPage(await openSettings(page, component));
    await expect((await sourceFacts(page, component)).commit).toContainText("（コミットしていない変更あり）");
    await submitAndWait(request, newName("working-tree"));
    await page.goto(`/components/${component}/logs`);
    await page.getByRole("textbox", { name: "ログの絞り込み" }).fill(word);
    await expect(page.getByLabel("ログの行").getByRole("listitem").first()).toContainText(word);
    expect(errors).toEqual([]);
  });
}
