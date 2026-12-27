// 受入条件の「データの送信の受入条件」（docs/requirements.md）を、本物の kaidoku-dev を相手に行ごとに試す。
// 画面で送ったものは kubectl でクラスタの中身を確かめ、後片付けも kubectl で行う。
import { expect, test, type APIRequestContext, type Page } from "@playwright/test";
import { parse } from "yaml";
import { call, cleanUpStep } from "./support/api";
import { kubectl } from "./support/kubectl";
import { deployment } from "./support/manifests";
import { namePrefix } from "./support/env";
import { collectErrors, testName, uniqueSuffix } from "./support/page";
import {
  chooseOperation,
  deleteDeployments,
  editorLines,
  editorToken,
  formField,
  formFieldLabel,
  getObject,
  manifestForm,
  objectExists,
  openKind,
  openYamlStep,
  pressScale,
  pressSubmit,
  replaceEditorLine,
  shownHover,
} from "./support/submit";
import { getTrace, mentions, submitWithoutRecording, waitForTraceOf, waitIdle } from "./support/trace";
import { rpc } from "./support/rpc";

const deploymentKind = "apps/v1 Deployment";

/** このファイルで作った Deployment。各テストのあとに消す。 */
const created: string[] = [];

/** このファイルで作った CRD の名前。各テストのあとに消す（CR も一緒に消える）。 */
const createdCrds: string[] = [];

test.afterEach(async ({ request }) => {
  // 記録の途中に消すと、その記録に入るので、記録が終わってから消す。
  await cleanUpStep(() => waitIdle(request));
  deleteDeployments(created.splice(0));
  for (const crd of createdCrds.splice(0)) {
    kubectl(["delete", "crd", crd, "--ignore-not-found", "--wait=false"]);
  }
});

/** Deployment を記録しないで作っておく（更新と削除の行の用意）。 */
async function prepareDeployment(request: APIRequestContext, name: string): Promise<void> {
  await waitIdle(request);
  created.push(name);
  await submitWithoutRecording(request, "create", deployment(name));
}

/** kubectl で読んだ Deployment の replicas と、最初のコンテナの image。 */
function deploymentSpec(name: string): { replicas: unknown; image: unknown } {
  const spec = getObject("deployment", name).spec as {
    replicas?: number;
    template?: { spec?: { containers?: { image?: string }[] } };
  };
  return { replicas: spec.replicas, image: spec.template?.spec?.containers?.[0]?.image };
}

test("Deployment のテンプレートを選び、YAML を編集して送信する", async ({ page, request }) => {
  const errors = collectErrors(page);
  const name = testName("yaml");
  await waitIdle(request);
  await openKind(page, deploymentKind);
  // テンプレートの metadata.name（web）、replicas、image の行を、エディタで書き換える。
  // コンテナの「- name: web」は先頭に - があるので、最初の正規表現には合わない。
  await replaceEditorLine(page, /^\s*name:\s*web$/, `name: ${name}`);
  await replaceEditorLine(page, /^\s*replicas:\s*\d+$/, "replicas: 2");
  await replaceEditorLine(page, /^\s*image:\s*\S+$/, "image: registry.k8s.io/pause:3.10");
  await expect(editorLines(page)).toContainText(new RegExp(`name:\\s${name}`));
  // フォームは同じ YAML を読むので、エディタの編集がフォームにも出る。
  await expect(formField(page, "metadata.name")).toHaveValue(name);

  await chooseOperation(page, "作成");
  created.push(name);
  await pressSubmit(page, "作成");

  // kubectl get -o yaml で、編集した内容のオブジェクトが作られたことを確かめる。
  expect(deploymentSpec(name)).toEqual({ replicas: 2, image: "registry.k8s.io/pause:3.10" });
  expect(errors).toEqual([]);
});

test("フォームで replicas を変え、image を入力して送信する", async ({ page, request }) => {
  const errors = collectErrors(page);
  const name = testName("form");
  await prepareDeployment(request, name);
  const image = "registry.k8s.io/pause:3.9";

  await openKind(page, deploymentKind);
  await formField(page, "metadata.name").fill(name);
  await formField(page, "spec.selector.matchLabels.app").fill(name);
  await formField(page, "spec.template.metadata.labels.app").fill(name);
  await formField(page, "spec.replicas").fill("5");
  await formField(page, "spec.template.spec.containers[0].image").fill(image);

  // YAML に変更が反映される。
  const lines = editorLines(page);
  await expect(lines).toContainText(new RegExp(`name:\\s${name}`));
  await expect(lines).toContainText(/replicas:\s5/);
  await expect(lines).toContainText(new RegExp(`image:\\s${image.replaceAll(".", "\\.")}`));

  await chooseOperation(page, "更新");
  await pressSubmit(page, "更新");

  // その内容でオブジェクトが更新される。
  expect(deploymentSpec(name)).toEqual({ replicas: 5, image });
  expect(errors).toEqual([]);
});

/** 用意する Deployment（manifests.ts の deployment）のコンテナの image。 */
const preparedImage = "registry.k8s.io/pause:3.10";

/**
 * テンプレートの名前、selector、Pod のラベル、コンテナの名前と image を、用意した Deployment にそろえる。
 * patch と apply はエディタのマニフェストをそのまま送るので、テンプレートのまま（app: web、コンテナ web）だと、
 * 変えられない selector を変えようとしたり、コンテナが増えたりする。
 */
async function matchPreparedDeployment(page: Page, name: string): Promise<void> {
  await formField(page, "metadata.name").fill(name);
  await formField(page, "spec.selector.matchLabels.app").fill(name);
  await formField(page, "spec.template.metadata.labels.app").fill(name);
  await formField(page, "spec.template.spec.containers[0].name").fill("main");
  await formField(page, "spec.template.spec.containers[0].image").fill(preparedImage);
}

/** kubectl で読んだ Deployment の、spec.replicas を持っている所有者（managedFields の行）。 */
function replicasOwners(name: string): { manager?: string; operation?: string; subresource?: string }[] {
  const obj = parse(kubectl(["get", "deployment", name, "-n", "default", "-o", "yaml", "--show-managed-fields"])) as {
    metadata?: {
      managedFields?: {
        manager?: string;
        operation?: string;
        subresource?: string;
        fieldsV1?: { "f:spec"?: Record<string, unknown> };
      }[];
    };
  };
  return (obj.metadata?.managedFields ?? [])
    .filter((m) => m.fieldsV1?.["f:spec"] !== undefined && "f:replicas" in (m.fieldsV1["f:spec"] ?? {}))
    .map(({ manager, operation, subresource }) => ({ manager, operation, subresource }));
}

test("patch で replicas を変え、マニフェストにないフィールドは残す", async ({ page, request }) => {
  const errors = collectErrors(page);
  const name = testName("patch");
  await prepareDeployment(request, name);
  // 画面のマニフェストにないラベルを kubectl で足しておく。patch は今のオブジェクトに重ねるので、このラベルは残る。
  kubectl(["label", "deployment", name, "-n", "default", "kaidoku-scenario=kept"]);

  await openKind(page, deploymentKind);
  await matchPreparedDeployment(page, name);
  await formField(page, "spec.replicas").fill("4");
  await expect(editorLines(page)).toContainText(/replicas:\s4/);

  await chooseOperation(page, "patch");
  await pressSubmit(page, "patch");

  expect(deploymentSpec(name)).toEqual({ replicas: 4, image: preparedImage });
  const obj = getObject("deployment", name) as {
    metadata?: { labels?: Record<string, string> };
    spec?: { template?: { spec?: { containers?: unknown[] } } };
  };
  expect(obj.metadata?.labels?.["kaidoku-scenario"]).toBe("kept");
  // コンテナは名前（main）で今のものに重なるので、増えない。
  expect(obj.spec?.template?.spec?.containers).toHaveLength(1);
  expect(errors).toEqual([]);
});

test("apply で、ほかの所有者が持つ replicas も上書きする", async ({ page, request }) => {
  const errors = collectErrors(page);
  const name = testName("apply");
  await prepareDeployment(request, name);
  // kubectl scale で replicas を 2 にする。replicas の所有者が kubectl の scale になるので、apply は所有者の衝突を
  // --force-conflicts で押し切って上書きすることになる。
  kubectl(["scale", "deployment", name, "-n", "default", "--replicas=2"]);
  expect(replicasOwners(name).some((m) => m.subresource === "scale")).toBe(true);

  await openKind(page, deploymentKind);
  await matchPreparedDeployment(page, name);
  await formField(page, "spec.replicas").fill("6");
  await expect(editorLines(page)).toContainText(/replicas:\s6/);

  await chooseOperation(page, "apply");
  await pressSubmit(page, "apply");

  expect(deploymentSpec(name)).toEqual({ replicas: 6, image: preparedImage });
  // replicas の所有者は kaidoku の Apply になり、scale の所有者からは外れる。
  const owners = replicasOwners(name);
  expect(owners).toContainEqual({ manager: "kaidoku", operation: "Apply", subresource: undefined });
  expect(owners.some((m) => m.subresource === "scale")).toBe(false);
  expect(errors).toEqual([]);
});

test("scale で replicas だけを変える", async ({ page, request }) => {
  const errors = collectErrors(page);
  const name = testName("scale");
  await prepareDeployment(request, name);

  // scale はエディタのマニフェストの名前と namespace だけを使う。テンプレートの image（nginx）やコンテナの名前（web）は
  // 送らないので、用意した Deployment の image はそのまま残る。
  await openKind(page, deploymentKind);
  await formField(page, "metadata.name").fill(name);
  await pressScale(page, 7);

  expect(deploymentSpec(name)).toEqual({ replicas: 7, image: preparedImage });
  // エディタのマニフェストは scale では変わらない（テンプレートの replicas: 3 のまま）。エディタは YAML を書く手順にある。
  await openYamlStep(page);
  await expect(editorLines(page)).toContainText(/replicas:\s3/);
  expect(errors).toEqual([]);
});

test("フィールドにカーソルを合わせる", async ({ page }) => {
  const errors = collectErrors(page);
  await openKind(page, deploymentKind);

  // YAML のエディタでは、キーにホバーするとスキーマの説明が出る（Kubernetes の OpenAPI の説明）。
  await editorToken(page, "replicas").hover();
  await expect(shownHover(page)).toContainText("Number of desired pods");
  await editorToken(page, "image").hover();
  await expect(shownHover(page)).toContainText("Container image name");

  // フォームでは、フィールドの名前にホバーすると説明が出る（ラベルの title。ブラウザの吹き出しは DOM にないので属性で確かめる）。
  await expect(formFieldLabel(page, "spec.replicas")).toHaveAttribute("title", /Number of desired pods/);
  await formFieldLabel(page, "spec.replicas").hover();
  expect(errors).toEqual([]);
});

/** シナリオで作る CRD。group は実行ごとに変え、ほかの実行の CRD と重ならないようにする。 */
function widgetCrd(group: string): string {
  return `apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata:
  name: widgets.${group}
spec:
  group: ${group}
  scope: Namespaced
  names:
    plural: widgets
    singular: widget
    kind: Widget
    listKind: WidgetList
  versions:
    - name: v1
      served: true
      storage: true
      schema:
        openAPIV3Schema:
          type: object
          properties:
            spec:
              type: object
              required: [size]
              properties:
                size:
                  type: integer
                  description: Size of the widget for the kaidoku scenario.
                color:
                  type: string
                  enum: [red, blue]
                  description: Color of the widget for the kaidoku scenario.
`;
}

/** CRD の種類が ListKinds に出て、GetKind がそのスキーマ（spec.size）を返すまで待つ。 */
async function waitKind(request: APIRequestContext, group: string): Promise<void> {
  const kind = { group, version: "v1", kind: "Widget" };
  await expect
    .poll(
      async () => {
        const { kinds = [] } = await call<{ kinds?: { group?: string; kind?: string }[] }>(
          request,
          rpc("ObjectService", "ListKinds"),
        );
        if (!kinds.some((k) => k.group === group && k.kind === "Widget")) {
          return false;
        }
        const res = await call(request, rpc("ObjectService", "GetKind", { kind }));
        return JSON.stringify(res).includes("Size of the widget");
      },
      { timeout: 2 * 60_000, intervals: [2_000, 5_000] },
    )
    .toBe(true);
}

test("CRD を送信し、その CR をテンプレートから作成する", async ({ page, request }) => {
  const errors = collectErrors(page);
  const suffix = uniqueSuffix();
  const group = `s${suffix}.scenarios.kaidoku.example`;
  const name = `${namePrefix}widget-${suffix}`;

  // CRD を送信する（画面と同じ SubmitObject で送る。CRD の作成の記録は確かめないので、記録しないで送る）。
  await waitIdle(request);
  createdCrds.push(`widgets.${group}`);
  await submitWithoutRecording(request, "create", widgetCrd(group));
  await waitKind(request, group);

  // CR をテンプレートから作る。テンプレートには必須の spec.size が入っている。
  await openKind(page, `${group}/v1 Widget`);
  await expect(editorLines(page)).toContainText("size");
  // 説明: エディタのホバーと、フォームのラベル。
  await editorToken(page, "size").hover();
  await expect(shownHover(page)).toContainText("Size of the widget for the kaidoku scenario.");
  await expect(formFieldLabel(page, "spec.size")).toHaveAttribute("title", /Size of the widget/);
  // フォーム: 名前と大きさを変え、スキーマにある color を足して選ぶ。
  await formField(page, "metadata.name").fill(name);
  await formField(page, "spec.size").fill("7");
  await manifestForm(page).getByLabel("spec にフィールドを足す").selectOption("color");
  await formField(page, "spec.color").selectOption({ label: "blue" });
  await expect(editorLines(page)).toContainText(/size:\s7/);
  await expect(editorLines(page)).toContainText(/color:\sblue/);

  await chooseOperation(page, "作成");
  await pressSubmit(page, "作成");

  const cr = getObject(`widgets.${group}`, name);
  expect(cr.spec).toEqual({ size: 7, color: "blue" });
  expect(errors).toEqual([]);
});

test("作成したオブジェクトを削除する", async ({ page, request }) => {
  const errors = collectErrors(page);
  const name = testName("delete");
  await prepareDeployment(request, name);

  await openKind(page, deploymentKind);
  await formField(page, "metadata.name").fill(name);
  await chooseOperation(page, "削除");
  const result = await pressSubmit(page, "削除");

  // オブジェクトが削除される。
  await expect.poll(() => objectExists("deployment", name), { timeout: 60_000 }).toBe(false);

  // その処理もトレースされる: 削除のトレースが記録を終え、一覧に出て、Deployment のキーを指すステップがある。
  const summary = await waitForTraceOf(request, name, "OPERATION_DELETE");
  const trace = await getTrace(request, summary.id);
  expect((trace.steps ?? []).some((s) => mentions(s, `/deployments/default/${name}`))).toBe(true);
  await result.getByRole("link", { name: "この種類のトレースを見る" }).click();
  const item = page
    .getByRole("list", { name: "トレース", exact: true })
    .getByRole("listitem")
    .filter({ hasText: `apps/v1 Deployment default/${name} の削除` });
  await expect(item).toBeVisible();
  await item.getByRole("link", { name: `apps/v1 Deployment default/${name}` }).click();
  await expect(page.getByRole("heading", { name: `トレース ${summary.id}` })).toBeVisible();
  await expect(page.getByLabel("記録の状態")).toContainText("完了");
  await expect(page.getByRole("list", { name: "ステップ", exact: true }).getByRole("listitem").first()).toBeVisible();
  expect(errors).toEqual([]);
});
