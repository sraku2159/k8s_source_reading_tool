// バージョンの選び方と、起動の前の確認を、本物の kaidoku-dev で確かめる。クラスタは起動し直さない（確認は、いつも
// 「起動しない」で閉じる）。正式リリースの一覧は、本物の GitHub に確かめる。名前の頭の [番号] は、画面と操作の一覧の番号。
import { expect, test, type APIRequestContext, type Locator, type Page } from "@playwright/test";
import { call, clusterStatus } from "./support/api";
import { ensureClusterRunning } from "./support/cluster";
import { components } from "./support/env";
import { collectErrors, openOverview } from "./support/page";
import { rpc } from "./support/rpc";

const kcm = "kube-controller-manager";

/** GitHub に確かめ終わるまで待つ時間。バックエンドは15秒で打ち切る。 */
const releasesTimeoutMs = 30_000;

test.beforeEach(async ({ request }) => {
  await ensureClusterRunning(request);
});

const controls = (page: Page) => page.getByRole("region", { name: "クラスタの操作" });
const versionInput = (page: Page) => controls(page).getByRole("combobox", { name: "Kubernetes のバージョン" });
const pinInput = (page: Page, component: string) =>
  controls(page).getByRole("combobox", { name: `${component} のバージョン` });
const dialogOf = (page: Page) => page.getByRole("dialog", { name: "起動の前の確認" });
const part = (dialog: Locator, title: string) => dialog.getByRole("region", { name: title, exact: true });

interface ReleasesJson {
  sources?: { source: string; releases?: { tag: string; line?: string }[]; problem?: string }[];
}

/** Kubernetes の正式リリースのタグ（新しいものから順）。 */
async function kubernetesReleases(request: APIRequestContext): Promise<string[]> {
  const { sources = [] } = await call<ReleasesJson>(request, rpc("ReleaseService", "ListReleases"));
  const list = sources.find((s) => s.source === "kubernetes");
  expect(list?.problem ?? "", "GitHub に確かめたときのエラー").toBe("");
  return (list?.releases ?? []).map((r) => r.tag);
}

/** version（v1.36.0 の形）の、マイナーバージョンを by だけ下げたもの。 */
function olderMinor(version: string, by: number): string {
  const [, major, minor] = /^v(\d+)\.(\d+)\./.exec(version) ?? [];
  expect(minor, `最後に起動したバージョン: ${version}`).toBeDefined();
  return `v${major}.${Number(minor) - by}.0`;
}

/** 最後に起動したバージョンが入力に入るまで待って、それを返す。 */
async function lastStarted(page: Page): Promise<string> {
  const input = versionInput(page);
  await expect(input).toBeEnabled();
  await expect(input).toHaveValue(/^v\d+\.\d+\.\d+$/);
  return input.inputValue();
}

/** 「クラスタを起動」を押して確認を開く。見込みを読み終わるまで待つ。 */
async function openConfirm(page: Page): Promise<Locator> {
  await controls(page).getByRole("button", { name: "クラスタを起動", exact: true }).click();
  const dialog = dialogOf(page);
  await expect(part(dialog, "ビルドと起動")).toBeVisible({ timeout: 60_000 });
  return dialog;
}

/** 「起動しない」で閉じ、クラスタが動いたままなのを確かめる。 */
async function closeWithoutStarting(page: Page, request: APIRequestContext): Promise<void> {
  await dialogOf(page).getByRole("button", { name: "起動しない" }).click();
  await expect(dialogOf(page)).toBeHidden();
  const status = await clusterStatus(request);
  expect(status.operation).toBe("");
  expect(status.components.filter((c) => c.state !== "running")).toEqual([]);
}

test("[24][26][27] 正式リリースを GitHub に確かめ直し、最新を入力し、一覧から選ぶ", async ({ page, request }) => {
  const errors = collectErrors(page);
  await openOverview(page);
  await lastStarted(page);
  const notice = controls(page).getByRole("region", { name: "正式リリース" });
  const check = notice.getByRole("button", { name: "GitHub に確かめ直す" });
  await check.click();
  await expect(check).toBeEnabled({ timeout: releasesTimeoutMs });
  const tags = await kubernetesReleases(request);
  const latest = tags[0];
  expect(tags.filter((t) => /alpha|beta|rc/.test(t))).toEqual([]);
  await expect(notice).toContainText(`最新の正式リリースは ${latest} です。`);
  await expect(notice).toContainText("に確かめました。");
  await expect(notice.getByRole("alert")).toHaveCount(0);

  // 「v… を入力する」は、入力に入れるだけで起動しない。
  const input = versionInput(page);
  await input.fill("");
  await notice.getByRole("button", { name: `${latest} を入力する` }).click();
  await expect(input).toHaveValue(latest);
  await expect(controls(page).getByLabel("起動するバージョン")).toContainText(latest);
  await expect(notice.getByRole("button", { name: `${latest} を入力する` })).toHaveCount(0);

  // 文字で絞って、一覧から選ぶ。
  const line = latest.split(".").slice(0, 2).join(".");
  const wanted = tags.find((t) => !t.startsWith(`${line}.`)) ?? "";
  await input.fill(wanted.split(".").slice(0, 2).join("."));
  // ページには、ほかの入力の option（見えないもの）もあるので、この入力の一覧の中だけを見る。
  await expect(input).toHaveAttribute("aria-controls", /./);
  const options = page.locator(`[id="${(await input.getAttribute("aria-controls")) ?? ""}"]`).getByRole("option");
  await expect(options.first()).toBeVisible();
  await expect(options.filter({ hasText: latest })).toHaveCount(0);
  await options.filter({ has: page.getByText(wanted, { exact: true }) }).click();
  await expect(input).toHaveValue(wanted);
  await expect(dialogOf(page)).toBeHidden();
  expect((await clusterStatus(request)).operation).toBe("");
  expect(errors).toEqual([]);
});

test("[25] バージョンを空にすると、最新の正式リリースで起動すると書く", async ({ page, request }) => {
  const errors = collectErrors(page);
  await openOverview(page);
  await lastStarted(page);
  const latest = (await kubernetesReleases(request))[0];
  await versionInput(page).fill("");
  await expect(controls(page).getByLabel("起動するバージョン")).toHaveText(
    `入力が空なので、デフォルトの ${latest}（最新の正式リリース）で起動します。`,
  );
  const dialog = await openConfirm(page);
  await expect(part(dialog, "ビルドと起動").getByRole("row").filter({ hasText: "kube-apiserver" })).toContainText(
    latest,
  );
  await closeWithoutStarting(page, request);
  expect(errors).toEqual([]);
});

test("[43][46][50][52] 同じバージョンの確認に、起動し直すものと、残るデータと、変えた起動オプションが出る", async ({
  page,
  request,
}) => {
  const errors = collectErrors(page);
  await openOverview(page);
  const last = await lastStarted(page);
  const dialog = await openConfirm(page);
  const builds = part(dialog, "ビルドと起動");
  await expect(builds).toContainText(`動いている ${components.length} 個のプロセスを止めて`);
  for (const name of components) {
    await expect(builds.getByRole("row").filter({ hasText: name })).toHaveCount(1);
  }
  await expect(builds.getByRole("row").filter({ hasText: kcm })).toContainText(last);
  await expect(part(dialog, "変えた起動オプション")).toBeVisible();

  // データは「残す」が選ばれている。「消す」を選ぶと、消えるものと残るものと、ボタンの文が変わる。
  const data = part(dialog, "残っているデータ");
  const keep = data.getByRole("radio", { name: "残して起動" });
  const reset = data.getByRole("radio", { name: "消して起動" });
  await expect(keep).toBeChecked();
  await expect(data).toContainText("ゴール、トレース、スナップショットは、この選択では消えません。");
  await reset.check();
  await expect(dialog.getByRole("button", { name: "データを消して起動" })).toBeVisible();
  await expect(dialog.getByRole("button", { name: "この内容で起動" })).toHaveCount(0);
  await closeWithoutStarting(page, request);

  // 閉じて開き直すと、「残す」に戻っている。
  const again = await openConfirm(page);
  await expect(part(again, "残っているデータ").getByRole("radio", { name: "残して起動" })).toBeChecked();
  await expect(again.getByRole("button", { name: "この内容で起動" })).toBeVisible();
  await closeWithoutStarting(page, request);
  expect(errors).toEqual([]);
});

test("[47][49] 古いバージョンを選ぶと、データを読めないかもしれないことと、トレースが消える条件を出す", async ({
  page,
  request,
}) => {
  const errors = collectErrors(page);
  await openOverview(page);
  const older = olderMinor(await lastStarted(page), 1);
  await versionInput(page).fill(older);
  await page.keyboard.press("Escape");
  const dialog = await openConfirm(page);
  await expect(part(dialog, "ビルドと起動").getByRole("row").filter({ hasText: kcm })).toContainText(`→ ${older}`);
  const data = part(dialog, "残っているデータ");
  const warning = data.getByRole("alert").filter({ hasText: "データを書いたバージョンより古いバージョンで開きます" });
  await expect(warning).toContainText(`それより古い ${older} で開きます。`);
  await expect(part(dialog, "前に記録したトレース")).toContainText(
    "最後に起動したバージョンから変わります。起動するバージョンと違うバージョンで記録したトレースのうち、ゴールに結んでいないものは",
  );
  // 「消して起動」を選ぶと、古いバージョンで開くことはないので、警告は消える。
  await data.getByRole("radio", { name: "消して起動" }).check();
  await expect(warning).toHaveCount(0);
  await closeWithoutStarting(page, request);
  expect(errors).toEqual([]);
});

test("[31][32][34][51] コンポーネントごとに変えると、範囲から外れる組み合わせを知らせ、渡し方を選べる", async ({
  page,
  request,
}) => {
  const errors = collectErrors(page);
  await openOverview(page);
  const last = await lastStarted(page);
  const region = controls(page);
  // 前の起動でコンポーネントごとに変えていたら、そろえてから始める。
  const align = region.getByRole("button", { name: "全部そろえる" });
  if (await align.isEnabled()) {
    await align.click();
  }
  await expect(region.getByLabel("別のバージョンにするコンポーネント")).toHaveText(
    "すべてのコンポーネントを、上の「Kubernetes のバージョン」に合わせて起動します。",
  );
  await region.getByRole("button", { name: "コンポーネントごとに変える" }).click();
  const older = olderMinor(last, 2);
  await pinInput(page, kcm).fill(older);
  await page.keyboard.press("Escape");

  // 公式の範囲では、kube-controller-manager は kube-apiserver の1つ前まで。2つ前にすると外れる。
  const skew = region.getByRole("alert").filter({ hasText: "公式の範囲から外れるバージョンの組み合わせ" });
  // 公式の範囲はマイナーバージョンで決まるので、パッチのバージョンは書かない。
  const olderLine = older.replace(/^v(\d+\.\d+)\..*$/, "$1");
  await expect(skew).toContainText(`${kcm} ${olderLine}`);
  await expect(skew).toContainText("マイナーバージョンが 2 離れています。公式の範囲は、1 バージョン前までです。");

  // 確認にも同じ通知が出て、起動オプションの渡し方を選べる。
  const dialog = await openConfirm(page);
  await expect(dialog.getByRole("alert").filter({ hasText: "公式の範囲から外れる" })).toContainText(
    `${kcm} ${olderLine}`,
  );
  await expect(part(dialog, "ビルドと起動").getByRole("row").filter({ hasText: kcm })).toContainText(older);
  await expect(part(dialog, "ビルドと起動").getByRole("row").filter({ hasText: "kube-scheduler" })).toContainText(last);
  const mode = dialog.getByRole("radiogroup", { name: "起動オプションの渡し方" });
  await expect(mode.getByRole("radio", { name: "そのまま起動" })).toBeChecked();
  await mode.getByRole("radio", { name: "合わせて起動" }).check();
  await closeWithoutStarting(page, request);

  // 「全部そろえる」で、入力も通知も消える。渡し方は選べなくなり、その理由が出る。
  await align.click();
  await expect(pinInput(page, kcm)).toHaveValue("");
  await expect(skew).toHaveCount(0);
  const plain = await openConfirm(page);
  await expect(plain.getByRole("radio", { name: "合わせて起動" })).toBeDisabled();
  await expect(plain).toContainText("すべて同じバージョンで起動するときは、いつも「合わせて起動」になります。");
  await closeWithoutStarting(page, request);
  expect(errors).toEqual([]);
});
