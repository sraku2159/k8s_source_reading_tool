import { Code, ConnectError } from "@connectrpc/connect";
import { act, cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ApiProvider } from "../../api/ApiProvider";
import { BreakpointsProvider } from "../breakpoint/BreakpointsProvider";
import { create, type MessageInitShape } from "@bufbuild/protobuf";
import {
  CaptureSizeSource,
  RecordingEndReason,
  RecordingFailureReason,
  RecordingStartFailureSchema,
  type GetKindRequest,
  type GetKindResponseSchema,
  type SubmitObjectRequest,
} from "../../gen/ui/v1/ui_pb";
import { createFakeTransport, type FakeServices } from "../../testing/fakeApi";
import { PlainYamlEditor } from "../../testing/PlainYamlEditor";
import { UiProvider } from "../../ui/UiProvider";
import { SubmitPage } from "./SubmitPage";
import { YamlEditorProvider, type RenderYamlEditor, type YamlEditorProps } from "./YamlEditor";

afterEach(cleanup);

const plainEditor: RenderYamlEditor = (props) => <PlainYamlEditor {...props} />;

function renderPage(services: FakeServices, editor: RenderYamlEditor = plainEditor, url = "/submit") {
  return render(
    <UiProvider>
      <ApiProvider transport={createFakeTransport(services)}>
        <BreakpointsProvider>
          <YamlEditorProvider render={editor}>
            <MemoryRouter initialEntries={[url]}>
              <SubmitPage />
            </MemoryRouter>
          </YamlEditorProvider>
        </BreakpointsProvider>
      </ApiProvider>
    </UiProvider>,
  );
}

const kinds = [
  { group: "apps", version: "v1", kind: "Deployment" },
  { group: "", version: "v1", kind: "Pod" },
  { group: "example.com", version: "v1alpha1", kind: "Widget" },
];

const templates: Record<string, string> = {
  Pod: "apiVersion: v1\nkind: Pod\nmetadata:\n  name: example\n",
  // バックエンドの組み込みの Deployment のテンプレートと同じ形（配列の - を字下げしない）。
  Deployment: `apiVersion: apps/v1
kind: Deployment
metadata:
  name: web
  namespace: default
spec:
  replicas: 3
  selector:
    matchLabels:
      app: web
  template:
    metadata:
      labels:
        app: web
    spec:
      containers:
      - name: web
        image: nginx:1.27
`,
  Widget: 'apiVersion: example.com/v1alpha1\nkind: Widget\nmetadata:\n  name: example\nspec:\n  color: ""\n',
};

type GetKindResponseInit = MessageInitShape<typeof GetKindResponseSchema>;
type FieldSchemaInit = NonNullable<GetKindResponseInit["schema"]>;

const kindField: FieldSchemaInit = {
  type: "object",
  fields: [{ name: "kind", type: "string", description: "Kind is a string value.", required: true }],
};

/** 種類ごとのフィールドのツリー。ここにない種類は kindField を返す。 */
const schemas: Record<string, FieldSchemaInit> = {
  Deployment: {
    type: "object",
    fields: [
      { name: "kind", type: "string", required: true },
      {
        name: "spec",
        type: "object",
        fields: [
          { name: "replicas", type: "integer", description: "Number of desired pods." },
          {
            name: "template",
            type: "object",
            fields: [
              {
                name: "spec",
                type: "object",
                fields: [
                  {
                    name: "containers",
                    type: "array",
                    items: {
                      type: "object",
                      fields: [
                        { name: "name", type: "string", required: true },
                        { name: "image", type: "string", description: "Container image name." },
                      ],
                    },
                  },
                ],
              },
            ],
          },
        ],
      },
    ],
  },
  // CRD の openAPIV3Schema から作ったフィールドのツリー。
  Widget: {
    type: "object",
    fields: [
      {
        name: "spec",
        type: "object",
        fields: [
          { name: "color", type: "string", required: true },
          { name: "size", type: "string", enum: ["small", "large"], description: "Size of the widget." },
        ],
      },
    ],
  },
};

/** 種類の一覧とテンプレートを返すフェイクの ObjectService。受けた GetKind と SubmitObject の要求を覚える。 */
function fakeObjects(submit: FakeServices["objects"] = {}) {
  const getKindRequests: GetKindRequest[] = [];
  const submitRequests: SubmitObjectRequest[] = [];
  const objects: FakeServices["objects"] = {
    listKinds: () => ({ kinds }),
    getKind: (req) => {
      getKindRequests.push(req);
      return {
        template: templates[req.kind?.kind ?? ""] ?? "",
        schema: schemas[req.kind?.kind ?? ""] ?? kindField,
      };
    },
    submitObject: (req) => {
      submitRequests.push(req);
      return {
        kind: { group: "", version: "v1", kind: "Pod" },
        namespace: "default",
        name: "web",
        uid: "0b9a-uid",
        resourceVersion: "42",
      };
    },
    ...submit,
  };
  return { objects, getKindRequests, submitRequests };
}

const editor = () => screen.getByLabelText<HTMLTextAreaElement>("マニフェスト");
const nextButton = () => screen.getByRole<HTMLButtonElement>("button", { name: "次へ" });
const sendButton = () => screen.getByRole<HTMLButtonElement>("button", { name: "送信" });

/** 「次へ」を2回押して、送る手順へ進む。 */
function toSendStep() {
  fireEvent.click(nextButton());
  fireEvent.click(nextButton());
}

/** 手順の見出しを押して、YAML を書く手順へ戻る。 */
function toYamlStep() {
  fireEvent.click(screen.getByRole("button", { name: /YAML を書く/ }));
}

/** 種類の一覧を開いて返す。 */
async function openKinds() {
  fireEvent.click(await screen.findByRole("button", { name: /^種類 / }));
  return screen.findByRole("listbox", { name: "種類を探す" });
}

async function choose(label: string) {
  fireEvent.click(within(await openKinds()).getByRole("option", { name: label }));
}

describe("SubmitPage", () => {
  it("lists the kinds, core ones by their version only, in the order of their labels", async () => {
    renderPage({ objects: fakeObjects().objects });
    expect((await screen.findByLabelText("種類")).textContent).toBe("種類を選んでください");
    const names = within(await openKinds())
      .getAllByRole("option")
      .map((o) => o.getAttribute("aria-label"));
    expect(names).toEqual(["apps/v1 Deployment", "example.com/v1alpha1 Widget", "v1 Pod"]);
    expect(screen.queryByLabelText("マニフェスト")).toBeNull();
  });

  it("shows what each kind is for before one is chosen, and finds kinds by those words", async () => {
    let reads = 0;
    let answer = () => {};
    const answered = new Promise<void>((resolve) => (answer = resolve));
    renderPage({
      objects: fakeObjects({
        describeKinds: async () => {
          reads++;
          await answered;
          return {
            descriptions: [
              { kind: kinds[0], description: "Deployment enables declarative updates for Pods and ReplicaSets." },
              { kind: kinds[1], description: "Pod is a collection of containers that can run on a host." },
              { kind: kinds[2], description: "" },
            ],
          };
        },
      }).objects,
    });
    const list = await openKinds();
    expect(within(list).getByRole("option", { name: "v1 Pod" }).textContent).toContain("説明を取得中");
    // 説明を読み終わるまでは、説明に含まれる語では見つからない。0 件でも、読んでいる途中だと分かる。
    fireEvent.change(screen.getByRole("combobox", { name: "種類を探す" }), { target: { value: "containers" } });
    expect(within(list).queryAllByRole("option")).toEqual([]);
    const reading = "種類の説明を取得中です。終わるまでは、名前だけで探せます。";
    expect(screen.getByText(reading)).toBeTruthy();
    answer();
    await within(list).findByRole("option", { name: "v1 Pod" });
    expect(screen.queryByText(reading)).toBeNull();
    fireEvent.change(screen.getByRole("combobox", { name: "種類を探す" }), { target: { value: "" } });
    await within(list).findByText("Pod is a collection of containers that can run on a host.");
    expect(within(list).getByRole("option", { name: "example.com/v1alpha1 Widget" }).textContent).toContain(
      "説明はありません。",
    );
    fireEvent.change(screen.getByRole("combobox", { name: "種類を探す" }), { target: { value: "containers host" } });
    expect(
      within(list)
        .getAllByRole("option")
        .map((o) => o.getAttribute("aria-label")),
    ).toEqual(["v1 Pod"]);
    fireEvent.keyDown(screen.getByRole("combobox", { name: "種類を探す" }), { key: "Enter" });
    await act(async () => {});
    expect(screen.getByLabelText("種類").textContent).toBe("v1 Pod");
    expect(editor().value).toBe(templates.Pod);

    // 一覧を開き直すと、選んでいる種類が選ばれた状態になる。説明は読み直さない。
    const again = await openKinds();
    const pod = within(again).getByRole("option", { name: "v1 Pod" });
    expect(pod.textContent).toContain("選択中");
    expect(pod.getAttribute("aria-selected")).toBe("true");
    expect(reads).toBe(1);
  });

  it("still lets a kind be chosen when descriptions cannot be read, says why, and reads them again on reopening", async () => {
    let reads = 0;
    renderPage({
      objects: fakeObjects({
        describeKinds: () => {
          reads++;
          if (reads === 1) {
            throw new ConnectError("connection refused", Code.Unavailable);
          }
          return {
            descriptions: [{ kind: kinds[1], description: "Pod is a collection of containers." }],
            unreadReason: "OpenAPI v3 of apps/v1: not found",
          };
        },
      }).objects,
    });
    const list = await openKinds();
    expect((await screen.findByRole("alert")).textContent).toContain("種類の説明の取得に失敗しました");
    fireEvent.click(within(list).getByRole("option", { name: "v1 Pod" }));
    await act(async () => {});
    expect(editor().value).toBe(templates.Pod);

    const again = await openKinds();
    await within(again).findByText("Pod is a collection of containers.");
    expect(within(again).getByRole("option", { name: "apps/v1 Deployment" }).textContent).toContain(
      "説明を読めませんでした。",
    );
    expect(screen.getByText(/一部の種類の説明を読めませんでした/)).toBeTruthy();
    expect(screen.getByText("OpenAPI v3 of apps/v1: not found")).toBeTruthy();
  });

  it("stops before sending a YAML that cannot be read, says why, and goes on once it is fixed", async () => {
    const fake = fakeObjects();
    renderPage({ objects: fake.objects });
    const reason = () => screen.queryByRole("note", { name: "次へ進めない理由" });
    expect(reason()?.textContent).toContain("種類を選ぶと、次へ進めます");
    await choose("v1 Pod");
    await act(async () => {});
    expect(reason()).toBeNull();
    expect(nextButton().disabled).toBe(false);

    fireEvent.change(editor(), { target: { value: "apiVersion: v1\nkind: Pod\nmetadata: {name: web\n" } });
    expect(nextButton().disabled).toBe(true);
    expect(reason()?.textContent).toContain("YAML の書き方が正しくないので、送れません");
    expect(reason()?.textContent).toContain("元のエラーを見る");
    // 手順の見出しを押しても、送る手順へは進めない。
    fireEvent.click(screen.getByRole("button", { name: /送る/ }));
    expect(screen.queryByRole("button", { name: "送信" })).toBeNull();

    fireEvent.change(editor(), { target: { value: templates.Pod } });
    expect(reason()).toBeNull();
    toSendStep();
    expect(sendButton().disabled).toBe(false);
  });

  it("loads the template of the chosen kind into the editor, CRDs included", async () => {
    const fake = fakeObjects();
    renderPage({ objects: fake.objects });
    await choose("v1 Pod");
    await act(async () => {});
    expect(editor().value).toBe(templates.Pod);
    expect(fake.getKindRequests.map((r) => r.kind)).toMatchObject([{ group: "", version: "v1", kind: "Pod" }]);

    await choose("example.com/v1alpha1 Widget");
    await act(async () => {});
    expect(editor().value).toBe(templates.Widget);
    expect(fake.getKindRequests.at(-1)?.kind).toMatchObject({ group: "example.com", version: "v1alpha1" });
  });

  it("keeps the edited YAML when the chosen kind is chosen again", async () => {
    const fake = fakeObjects();
    renderPage({ objects: fake.objects });
    await choose("v1 Pod");
    await act(async () => {});
    const edited = "apiVersion: v1\nkind: Pod\nmetadata:\n  name: edited\n";
    fireEvent.change(editor(), { target: { value: edited } });
    await choose("v1 Pod");
    await act(async () => {});
    expect(editor().value).toBe(edited);
    expect(fake.getKindRequests).toHaveLength(1);
  });

  it("explains the chosen kind beside the editor, with its fields", async () => {
    renderPage({
      objects: fakeObjects().objects,
      sources: {
        findKindDefinition: (req) => {
          expect(req.kind).toMatchObject({ group: "apps", version: "v1", kind: "Deployment" });
          return {
            component: "kube-apiserver",
            links: [{ position: { path: "staging/src/k8s.io/api/apps/v1/types.go", line: 40n, column: 6n } }],
          };
        },
      },
    });
    expect(await screen.findByText("種類を選ぶと、その種類の説明が出ます。")).toBeTruthy();
    await choose("apps/v1 Deployment");
    await act(async () => {});
    const tabs = screen.getByRole("tablist", { name: "apps/v1 Deployment の説明" });
    fireEvent.click(within(tabs).getByRole("tab", { name: "定義" }));
    const link = await screen.findByRole("link", { name: "staging/src/k8s.io/api/apps/v1/types.go:40" });
    expect(link.getAttribute("href")).toContain("/components/kube-apiserver/code?");
    fireEvent.click(within(tabs).getByRole("tab", { name: "フィールド" }));
    const spec = screen.getByRole("listitem", { name: "spec" });
    expect(within(spec).queryByText("replicas")).toBeNull();
    fireEvent.click(within(spec).getByRole("button", { name: "spec の子のフィールド" }));
    const replicas = within(spec).getByRole("listitem", { name: "spec.replicas" });
    expect(within(replicas).getByText("integer")).toBeTruthy();
    expect(within(replicas).getByText("Number of desired pods.")).toBeTruthy();
    // YAML のエディタはそのまま使える。
    expect(editor().value).toBe(templates.Deployment);
  });

  it("replaces the edited YAML with the template when another kind is chosen", async () => {
    renderPage({ objects: fakeObjects().objects });
    await choose("v1 Pod");
    await act(async () => {});
    fireEvent.change(editor(), { target: { value: "edited: true\n" } });
    expect(editor().value).toBe("edited: true\n");
    await choose("apps/v1 Deployment");
    await act(async () => {});
    expect(editor().value).toBe(templates.Deployment);
  });

  it("gives the editor the schema as a JSON Schema for descriptions and completion", async () => {
    const seen: YamlEditorProps[] = [];
    const spyEditor: RenderYamlEditor = (props) => {
      seen.push(props);
      return <PlainYamlEditor {...props} />;
    };
    renderPage({ objects: fakeObjects().objects }, spyEditor);
    await choose("v1 Pod");
    await act(async () => {});
    expect(seen.at(-1)?.schemaId).toBe("/v1/Pod");
    expect(seen.at(-1)?.schema).toEqual({
      $schema: "http://json-schema.org/draft-07/schema#",
      type: "object",
      properties: { kind: { type: "string", description: "Kind is a string value." } },
      required: ["kind"],
    });
  });

  it("submits the edited YAML with the chosen operation and shows the result", async () => {
    let release: () => void = () => {};
    const gate = new Promise<void>((r) => (release = r));
    const fake = fakeObjects();
    const submitObject = fake.objects?.submitObject;
    renderPage({
      objects: {
        ...fake.objects,
        submitObject: async (req, ctx) => {
          await gate;
          return submitObject!(req, ctx);
        },
      },
    });
    await choose("v1 Pod");
    await act(async () => {});
    const manifest = "apiVersion: v1\nkind: Pod\nmetadata:\n  name: web\n";
    fireEvent.change(editor(), { target: { value: manifest } });
    toSendStep();
    fireEvent.click(screen.getByLabelText("更新"));
    const button = screen.getByRole<HTMLButtonElement>("button", { name: "送信" });
    fireEvent.click(button);
    await screen.findByText("送信中");
    expect(button.disabled).toBe(true);

    await act(async () => release());
    const result = await screen.findByRole("region", { name: "送信の結果" });
    expect(fake.submitRequests).toMatchObject([{ operation: "update", manifest }]);
    expect(button.disabled).toBe(false);
    expect(within(result).getByRole("heading").textContent).toBe("更新しました");
    const values = within(result)
      .getAllByRole("definition")
      .map((d) => d.textContent);
    expect(values).toEqual(["v1 Pod", "default", "web", "0b9a-uid", "42"]);
    const toTraces = within(result).getByRole("link", { name: "この種類のトレースを見る" });
    expect(toTraces.getAttribute("href")).toBe("/traces?kind=Pod");
  });

  it("warns when the snapshot space is short, lists what it deletes, and asks the backend to delete them on submit", async () => {
    const fake = fakeObjects({
      submitObject: (req) => {
        fake.submitRequests.push(req);
        return { name: "web", evictedCaptures: ["c-old"] };
      },
    });
    const mib = 1024n ** 2n;
    renderPage({
      objects: fake.objects,
      captures: {
        estimateCaptureSpace: () => ({
          components: [
            {
              component: "kube-controller-manager",
              budget: 100n * mib,
              used: 90n * mib,
              free: 10n * mib,
              upper: 30n * mib,
              short: true,
              evict: [
                {
                  id: "c-old",
                  component: "kube-controller-manager",
                  function: "pkg.syncDeployment",
                  diskUsage: 30n * mib,
                },
              ],
            },
          ],
          functions: [
            {
              component: "kube-controller-manager",
              function: "pkg.syncDeployment",
              sizeMax: 10n * mib,
              sizeMean: 8n * mib,
              sizeSamples: 4,
              sizeSource: CaptureSizeSource.COMPONENT,
              limit: 3,
              processes: 1,
              upper: 30n * mib,
            },
          ],
        }),
      },
    });
    await choose("v1 Pod");
    await act(async () => {});
    fireEvent.change(editor(), { target: { value: "apiVersion: v1\nkind: Pod\nmetadata:\n  name: web\n" } });
    toSendStep();
    const warning = await screen.findByRole("alert", { name: "スナップショットの空きが足りません" });
    expect(
      within(warning).getByRole("list", { name: "kube-controller-manager で消すスナップショット" }).textContent,
    ).toContain("c-old");
    expect(within(warning).getByLabelText("関数ごとの見積もり").textContent).toContain(
      "U は 10.0 MiB × 3 回 × 1 プロセス = 30.0 MiB",
    );
    expect(within(warning).getByLabelText("関数ごとの見積もり").textContent).toContain(
      "E はこれまでの記録がないので出せません。",
    );

    fireEvent.click(sendButton());
    const result = await screen.findByRole("region", { name: "送信の結果" });
    expect(fake.submitRequests).toMatchObject([{ evictCaptures: true }]);
    expect(within(result).getByLabelText("上限のため消したスナップショット").textContent).toContain(
      "1 個消しました（c-old）",
    );
  });

  it("does not say it will delete what it already deleted, when the recording then could not start", async () => {
    let deleted = false;
    const fake = fakeObjects({
      submitObject: () => {
        deleted = true;
        throw new ConnectError("start recording: tracefs is not mounted", Code.FailedPrecondition, undefined, [
          {
            desc: RecordingStartFailureSchema,
            value: create(RecordingStartFailureSchema, { component: "etcd", message: "tracefs is not mounted" }),
          },
        ]);
      },
    });
    const evict = [{ id: "c-old", component: "etcd", function: "main.main", diskUsage: 30n }];
    renderPage({
      objects: fake.objects,
      captures: {
        estimateCaptureSpace: () => ({
          components: [{ component: "etcd", upper: 30n, short: !deleted, evict: deleted ? [] : evict }],
          functions: [{ component: "etcd", function: "main.main" }],
        }),
      },
    });
    await choose("v1 Pod");
    await act(async () => {});
    toSendStep();
    await screen.findByRole("list", { name: "etcd で消すスナップショット" });
    fireEvent.click(sendButton());
    await screen.findByLabelText("記録を始められなかった");
    await vi.waitFor(() => expect(screen.queryByRole("list", { name: "etcd で消すスナップショット" })).toBeNull());
  });

  it("says that nothing is deleted when the space is short but a goal is unreadable", async () => {
    const unreadable = [{ kind: "goal", id: "goal-2", path: "/work/goals/goal-2", error: "unexpected end" }];
    const component = { component: "kube-controller-manager", upper: 30n, short: true, shortfall: 20n };
    const functions = [{ component: "kube-controller-manager", function: "pkg.syncDeployment" }];
    renderPage({
      objects: fakeObjects().objects,
      captures: { estimateCaptureSpace: () => ({ components: [component], functions, unreadable }) },
    });
    await choose("v1 Pod");
    await act(async () => {});
    fireEvent.change(editor(), { target: { value: "apiVersion: v1\nkind: Pod\nmetadata:\n  name: web\n" } });
    toSendStep();
    const warning = await screen.findByRole("alert", { name: "スナップショットの空きが足りません" });
    expect(warning.textContent).toContain("このまま送っても何も消しません");
    expect(warning.textContent).toContain("/work/goals/goal-2");
    expect(warning.textContent).not.toContain("で消すスナップショット");
  });

  it("does not ask the backend to delete snapshots when the space is enough", async () => {
    const fake = fakeObjects();
    renderPage({ objects: fake.objects });
    await choose("v1 Pod");
    await act(async () => {});
    fireEvent.change(editor(), { target: { value: "apiVersion: v1\nkind: Pod\nmetadata:\n  name: web\n" } });
    toSendStep();
    fireEvent.click(sendButton());
    await screen.findByRole("region", { name: "送信の結果" });
    expect(fake.submitRequests).toMatchObject([{ evictCaptures: false }]);
    expect(screen.queryByRole("alert", { name: "スナップショットの空きが足りません" })).toBeNull();
  });

  it("submits as create unless another operation is chosen, and can delete", async () => {
    const fake = fakeObjects();
    renderPage({ objects: fake.objects });
    await choose("v1 Pod");
    await act(async () => {});
    toSendStep();
    fireEvent.click(sendButton());
    await screen.findByText("作成しました");
    fireEvent.click(screen.getByLabelText("削除"));
    fireEvent.click(screen.getByRole("button", { name: "送信" }));
    await screen.findByText("削除しました");
    expect(fake.submitRequests.map((r) => r.operation)).toEqual(["create", "delete"]);
    expect(fake.submitRequests[0].manifest).toBe(templates.Pod);
  });

  it("sends patch and apply, and explains what each does while it is chosen", async () => {
    const fake = fakeObjects();
    renderPage({ objects: fake.objects });
    await choose("v1 Pod");
    await act(async () => {});
    toSendStep();
    expect(screen.queryByText(/重ねる差分/)).toBeNull();
    fireEvent.click(screen.getByLabelText("patch"));
    expect(screen.getByText(/今のオブジェクトに重ねる差分として送ります/)).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "送信" }));
    await screen.findByText("patch を送りました");
    fireEvent.click(screen.getByLabelText("apply"));
    expect(screen.getByText(/ほかのフィールドマネージャーが管理しているフィールドも上書きします/)).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "送信" }));
    await screen.findByText("apply を送りました");
    expect(fake.submitRequests.map((r) => r.operation)).toEqual(["patch", "apply"]);
  });

  it("scales a Deployment by sending only spec.replicas as a patch, and offers no scale for a Pod", async () => {
    const fake = fakeObjects();
    renderPage({ objects: fake.objects });
    await choose("v1 Pod");
    await act(async () => {});
    toSendStep();
    expect(screen.queryByRole("form", { name: "replicas の数を変える" })).toBeNull();
    expect(screen.getByText(/scale）は使えません。この種類には spec\.replicas がありません。/)).toBeTruthy();
    toYamlStep();
    await choose("apps/v1 Deployment");
    await act(async () => {});
    toSendStep();
    const form = screen.getByRole("form", { name: "replicas の数を変える" });
    fireEvent.change(within(form).getByLabelText("replicas"), { target: { value: "5" } });
    fireEvent.click(within(form).getByRole("button", { name: "scale" }));
    await screen.findByText("patch を送りました");
    expect(fake.submitRequests).toHaveLength(1);
    expect(fake.submitRequests[0].operation).toBe("patch");
    expect(JSON.parse(fake.submitRequests[0].manifest)).toEqual({
      apiVersion: "apps/v1",
      kind: "Deployment",
      metadata: { name: "web", namespace: "default" },
      spec: { replicas: 5 },
    });
    toYamlStep();
    expect(editor().value).toBe(templates.Deployment);
  });

  it("waits to submit while recording, links to the recording trace, and can stop the recording", async () => {
    let recording = true;
    let stops = 0;
    renderPage({
      objects: fakeObjects().objects,
      traces: {
        getRecording: () => ({ recording, traceId: recording ? "t1" : "" }),
        stopRecording: () => {
          stops++;
          recording = false;
          return { traceId: "t1" };
        },
      },
    });
    await choose("v1 Pod");
    await act(async () => {});
    toSendStep();
    const notice = await screen.findByLabelText("記録の状態");
    expect(notice.textContent).toContain("記録が終わるまで送信を待ちます");
    expect(within(notice).getByRole("link", { name: "トレース t1" }).getAttribute("href")).toBe("/traces/t1");
    const button = screen.getByRole<HTMLButtonElement>("button", { name: "送信" });
    expect(button.disabled).toBe(true);

    fireEvent.click(within(notice).getByRole("button", { name: "記録を止める" }));
    await vi.waitFor(() => expect(button.disabled).toBe(false));
    expect(stops).toBe(1);
    expect(screen.queryByLabelText("記録の状態")).toBeNull();
  });

  it("tells that the recording goes on while a component is stopped, and why it ended", async () => {
    let recording = true;
    renderPage({
      objects: fakeObjects().objects,
      breakpoints: { listBreakpoints: () => ({ stops: [{ component: "kube-apiserver" }] }) },
      traces: {
        getRecording: () =>
          recording
            ? { recording, traceId: "t1" }
            : { lastEnded: { traceId: "t1", reason: RecordingEndReason.REQUESTED, endedAt: { seconds: 1n } } },
        stopRecording: () => {
          recording = false;
          return { traceId: "t1" };
        },
      },
    });
    await choose("v1 Pod");
    await act(async () => {});
    toSendStep();
    const notice = await screen.findByLabelText("記録の状態");
    expect((await within(notice).findByLabelText("止まっているあいだの記録")).textContent).toContain(
      "kube-apiserver がブレークポイントで止まっているので、記録を続けています。",
    );
    fireEvent.click(within(notice).getByRole("button", { name: "記録を止める" }));
    expect((await screen.findByLabelText("記録が終わった理由")).textContent).toContain("記録を終える操作をしたか");
  });

  it("says the recording still finishes when stopping it ran out of time", async () => {
    renderPage({
      objects: fakeObjects().objects,
      traces: {
        getRecording: () => ({ recording: true, traceId: "t1" }),
        stopRecording: () => {
          throw new ConnectError("stop recording t1: context deadline exceeded", Code.DeadlineExceeded);
        },
      },
    });
    await choose("v1 Pod");
    await act(async () => {});
    toSendStep();
    const notice = await screen.findByLabelText("記録の状態");
    fireEvent.click(within(notice).getByRole("button", { name: "記録を止める" }));
    expect((await screen.findByRole("alert")).textContent).toBe(
      "記録の停止に失敗しました。記録が終わるのを待つあいだに時間が切れました。記録はこのあと終わります。元のエラーを見る[deadline_exceeded] stop recording t1: context deadline exceeded",
    );
  });

  it("links to the trace that the submission started recording", async () => {
    let recording = false;
    const fake = fakeObjects();
    const submitObject = fake.objects?.submitObject;
    renderPage({
      objects: {
        ...fake.objects,
        submitObject: (req, ctx) => {
          recording = true;
          return submitObject!(req, ctx);
        },
      },
      traces: { getRecording: () => ({ recording, traceId: recording ? "t9" : "" }) },
    });
    await choose("v1 Pod");
    await act(async () => {});
    toSendStep();
    fireEvent.click(sendButton());
    const result = await screen.findByRole("region", { name: "送信の結果" });
    const link = await within(result).findByRole("link", { name: "記録中のトレースを見る" });
    expect(link.getAttribute("href")).toBe("/traces/t9");
    expect(screen.getByRole<HTMLButtonElement>("button", { name: "送信" }).disabled).toBe(true);
  });

  it("does not hold the submission when the recording state cannot be read", async () => {
    renderPage({
      objects: fakeObjects().objects,
      traces: {
        getRecording: () => {
          throw new ConnectError("no recorder", Code.Unimplemented);
        },
      },
    });
    await choose("v1 Pod");
    await act(async () => {});
    toSendStep();
    expect(sendButton().disabled).toBe(false);
  });

  it("does not go on to the later steps with an empty YAML", async () => {
    renderPage({ objects: fakeObjects().objects });
    await choose("v1 Pod");
    await act(async () => {});
    fireEvent.change(editor(), { target: { value: "  \n" } });
    expect(nextButton().disabled).toBe(true);
    fireEvent.click(screen.getByRole("button", { name: /送る$/ }));
    expect(screen.queryByRole("button", { name: "送信" })).toBeNull();
    expect(editor()).toBeTruthy();
  });

  it("shows the Connect error code and message when the submission fails", async () => {
    const fake = fakeObjects({
      submitObject: () => {
        throw new ConnectError('pods "web" already exists', Code.AlreadyExists);
      },
    });
    renderPage({ objects: fake.objects });
    await choose("v1 Pod");
    await act(async () => {});
    toSendStep();
    fireEvent.click(sendButton());
    expect((await screen.findByLabelText("送信の失敗")).textContent).toBe(
      '送信に失敗しました。同じ名前のオブジェクトがすでにあります。元のエラーを見る[already_exists] pods "web" already exists',
    );
    expect(screen.getByRole<HTMLButtonElement>("button", { name: "送信" }).disabled).toBe(false);
  });

  it("tells that the recording started for the failed submission has ended, and reads the recording state again", async () => {
    let reads = 0;
    const fake = fakeObjects({
      submitObject: () => {
        throw new ConnectError('pods "web" already exists', Code.AlreadyExists, {
          "Kaidoku-Failed-Recording": "t3",
          "Kaidoku-Failed-Recording-State": "ended",
        });
      },
    });
    renderPage({
      objects: fake.objects,
      traces: {
        getRecording: () => {
          reads++;
          return { recording: false, traceId: "" };
        },
      },
    });
    await choose("v1 Pod");
    await act(async () => {});
    toSendStep();
    const before = reads;
    fireEvent.click(sendButton());
    const ended = await screen.findByLabelText("失敗した送信の記録");
    expect(ended.textContent).toBe(
      "この送信のために始めた記録（トレース t3）は終えました。次に送るオブジェクトは、新しい記録に入ります。",
    );
    expect(within(ended).getByRole("link", { name: "トレース t3" }).getAttribute("href")).toBe("/traces/t3");
    await vi.waitFor(() => expect(reads).toBeGreaterThan(before));
  });

  it.each([
    ["incomplete", "は終えましたが、終えるときにエラーが起きたので、トレースがそろっていないことがあります。"],
    [
      "continuing",
      "は続いています。時間切れなどで、オブジェクトが作られたかどうか分からないためです。このあとの処理も、このトレースに入ります。",
    ],
    ["ending", "を終えようとしましたが、まだ終わっていません。終わってから、次のオブジェクトを送ってください。"],
  ])("tells what became of the recording of the failed submission when it is %s", async (state, note) => {
    const fake = fakeObjects({
      submitObject: () => {
        throw new ConnectError("disk is full", Code.Internal, {
          "Kaidoku-Failed-Recording": "t3",
          "Kaidoku-Failed-Recording-State": state,
        });
      },
    });
    renderPage({ objects: fake.objects });
    await choose("v1 Pod");
    await act(async () => {});
    toSendStep();
    fireEvent.click(sendButton());
    expect((await screen.findByLabelText("失敗した送信の記録")).textContent).toContain(
      `この送信のために始めた記録（トレース t3）${note}`,
    );
  });

  it.each([
    ["送信の失敗", new ConnectError("already exists", Code.AlreadyExists, { "Kaidoku-Evicted-Captures": "c-1,c-2" })],
    [
      "記録を始められなかった",
      new ConnectError("no tracefs", Code.FailedPrecondition, { "Kaidoku-Evicted-Captures": "c-1,c-2" }, [
        { desc: RecordingStartFailureSchema, value: { reason: RecordingFailureReason.TRACEFS_MISSING } },
      ]),
    ],
  ])("tells which snapshots were deleted before it ended as %s", async (label, error) => {
    const fake = fakeObjects({
      submitObject: () => {
        throw error;
      },
    });
    renderPage({ objects: fake.objects });
    await choose("v1 Pod");
    await act(async () => {});
    toSendStep();
    fireEvent.click(sendButton());
    const alert = await screen.findByLabelText(label);
    expect(within(alert).getByLabelText("上限のため消したスナップショット").textContent).toContain(
      "古いスナップショットを 2 個消しました（c-1、c-2）。",
    );
  });

  describe("while the submission gets no answer", () => {
    afterEach(() => vi.useRealTimers());

    /** 応答のない送信をして、送信中の表示が出るまで待つ。 */
    async function sendWithoutAnswer(breakpoints: FakeServices["breakpoints"]) {
      const fake = fakeObjects({ submitObject: () => new Promise(() => {}) });
      renderPage({ objects: fake.objects, breakpoints });
      await choose("v1 Pod");
      await act(async () => {});
      toSendStep();
      vi.useFakeTimers({ shouldAdvanceTime: true });
      fireEvent.click(sendButton());
      await screen.findByText("送信中");
    }

    it("names the components stopped at a breakpoint without waiting", async () => {
      await sendWithoutAnswer({
        listBreakpoints: () => ({ stops: [{ component: "kube-apiserver" }, { component: "etcd" }] }),
      });
      const reason = await screen.findByLabelText("送信を待っている理由");
      expect(reason.textContent).toContain("etcd、kube-apiserver がブレークポイントで止まっています。");
      expect(within(reason).getByRole("link").getAttribute("href")).toBe("/breakpoints");
    });

    it("tells the possible reasons only after an ordinary submission would have ended", async () => {
      await sendWithoutAnswer({});
      await act(() => vi.advanceTimersByTimeAsync(8000));
      expect(screen.queryByLabelText("送信を待っている理由")).toBeNull();
      await act(() => vi.advanceTimersByTimeAsync(2000));
      const reason = await screen.findByLabelText("送信を待っている理由");
      expect(reason.textContent).toBe(
        "まだ応答がありません。ほかのタブなどから先に送ったものが終わるのを待っているか、コンポーネントの処理に時間がかかっている可能性があります。",
      );
    });
  });

  it("tells to wait when the recording of the previous failed submission has not ended", async () => {
    const fake = fakeObjects({
      submitObject: () => {
        throw new ConnectError("the recording t3 of the previous failed submission has not ended", Code.Aborted);
      },
    });
    renderPage({ objects: fake.objects });
    await choose("v1 Pod");
    await act(async () => {});
    toSendStep();
    fireEvent.click(sendButton());
    expect((await screen.findByLabelText("送信の失敗")).textContent).toBe(
      "送信に失敗しました。前に失敗した送信の記録を終えている途中です。少し待ってから、もう一度送ってください。元のエラーを見る[aborted] the recording t3 of the previous failed submission has not ended",
    );
    expect(screen.queryByLabelText("失敗した送信の記録")).toBeNull();
  });

  it("shows why recording could not start, and resends the same manifest without recording on request", async () => {
    const requests: SubmitObjectRequest[] = [];
    const fake = fakeObjects({
      submitObject: (req) => {
        requests.push(req);
        if (!req.withoutRecording) {
          throw new ConnectError("start recording: tracefs is not mounted", Code.FailedPrecondition, undefined, [
            {
              desc: RecordingStartFailureSchema,
              value: create(RecordingStartFailureSchema, {
                component: "etcd",
                reason: RecordingFailureReason.TRACEFS_MISSING,
                message: "tracefs is not mounted",
              }),
            },
          ]);
        }
        return {
          kind: { group: "", version: "v1", kind: "Pod" },
          namespace: "default",
          name: "web",
          uid: "u",
          resourceVersion: "1",
        };
      },
    });
    renderPage({ objects: fake.objects });
    await choose("v1 Pod");
    await act(async () => {});
    const sent = editor().value;
    toSendStep();
    fireEvent.click(sendButton());
    const alert = await screen.findByLabelText("記録を始められなかった");
    expect(alert.textContent).toContain("記録を始められなかったので、送信しませんでした。");
    expect(within(screen.getByLabelText("記録を始められなかった理由")).getByRole("listitem").textContent).toBe(
      "etcd: コンポーネントのコンテナに tracefs がありません（/sys/kernel/tracing がマウントされていません）",
    );
    expect(alert.textContent).toContain("start recording: tracefs is not mounted");
    expect(alert.textContent).not.toContain("クラスタの準備ができていません");

    // エディタを書き換えても、送り直すのは記録を始められなかったときに送ったもの。
    toYamlStep();
    fireEvent.change(editor(), { target: { value: "kind: Pod\n" } });
    toSendStep();
    fireEvent.click(screen.getByRole("button", { name: "記録なしで送る" }));
    const result = await screen.findByLabelText("送信の結果");
    expect(requests.map((r) => [r.operation, r.manifest, r.withoutRecording])).toEqual([
      ["create", sent, false],
      ["create", sent, true],
    ]);
    expect(result.textContent).toContain("記録なしで送ったので、この送信のトレースはありません。");
    expect(within(result).queryByRole("link", { name: "この種類のトレースを見る" })).toBeNull();
  });

  it("treats a failed precondition without the recording detail as an ordinary failure", async () => {
    const fake = fakeObjects({
      submitObject: () => {
        throw new ConnectError("cluster is not running", Code.FailedPrecondition);
      },
    });
    renderPage({ objects: fake.objects });
    await choose("v1 Pod");
    await act(async () => {});
    toSendStep();
    fireEvent.click(sendButton());
    expect((await screen.findByLabelText("送信の失敗")).textContent).toContain(
      "。元のエラーを見る[failed_precondition] cluster is not running",
    );
    expect(screen.queryByRole("button", { name: "記録なしで送る" })).toBeNull();
  });

  it("shows why the kinds could not be listed", async () => {
    renderPage({
      objects: {
        listKinds: () => {
          throw new ConnectError("cluster is not running", Code.FailedPrecondition);
        },
      },
    });
    expect((await screen.findByRole("alert")).textContent).toBe(
      "種類の一覧の取得に失敗しました。クラスタの準備ができていません。クラスタを起動してから試してください。元のエラーを見る[failed_precondition] cluster is not running",
    );
  });

  it("says so when there is no kind to submit", async () => {
    renderPage({});
    await screen.findByText(/送信できる種類がありません/);
  });

  it("shows why the template could not be loaded", async () => {
    const fake = fakeObjects({
      getKind: () => {
        throw new ConnectError('no kind "v1 Pod"', Code.NotFound);
      },
    });
    renderPage({ objects: fake.objects });
    await choose("v1 Pod");
    expect((await screen.findByRole("alert")).textContent).toBe(
      'テンプレートの取得に失敗しました。対象が見つかりません。元のエラーを見る[not_found] no kind "v1 Pod"',
    );
  });
  it("submits the YAML after the form changes replicas and the image", async () => {
    const fake = fakeObjects();
    renderPage({ objects: fake.objects });
    await choose("apps/v1 Deployment");
    await act(async () => {});
    const form = screen.getByRole("region", { name: "フォーム" });
    const replicas = within(form).getByLabelText<HTMLInputElement>("spec.replicas");
    expect(replicas.closest("label")?.title).toBe("Number of desired pods.");
    fireEvent.change(replicas, { target: { value: "5" } });
    fireEvent.change(within(form).getByLabelText("spec.template.spec.containers[0].image"), {
      target: { value: "nginx:1.28" },
    });
    const want = templates.Deployment.replace("replicas: 3", "replicas: 5").replace("nginx:1.27", "nginx:1.28");
    expect(editor().value).toBe(want);

    toSendStep();
    fireEvent.click(screen.getByLabelText("更新"));
    fireEvent.click(sendButton());
    await screen.findByText("更新しました");
    expect(fake.submitRequests).toMatchObject([{ operation: "update", manifest: want }]);
  });

  it("shows the YAML edited in the editor in the form", async () => {
    renderPage({ objects: fakeObjects().objects });
    await choose("apps/v1 Deployment");
    await act(async () => {});
    fireEvent.change(editor(), { target: { value: templates.Deployment.replace("replicas: 3", "replicas: 2") } });
    expect(screen.getByLabelText<HTMLInputElement>("spec.replicas").value).toBe("2");
  });

  it("edits a custom resource with the form built from its CRD's schema", async () => {
    const fake = fakeObjects();
    renderPage({ objects: fake.objects });
    await choose("example.com/v1alpha1 Widget");
    await act(async () => {});
    fireEvent.change(screen.getByLabelText("spec.color"), { target: { value: "blue" } });
    fireEvent.click(screen.getByRole("button", { name: /^spec にフィールドを足す/ }));
    const choice = await screen.findByRole("option", { name: "size" });
    expect(choice.textContent).toContain("Size of the widget.");
    fireEvent.click(choice);
    const size = screen.getByLabelText<HTMLSelectElement>("spec.size");
    fireEvent.change(size, {
      target: { value: within(size).getByRole<HTMLOptionElement>("option", { name: "large" }).value },
    });

    toSendStep();
    fireEvent.click(sendButton());
    await screen.findByText("作成しました");
    expect(fake.submitRequests[0].manifest).toBe(
      "apiVersion: example.com/v1alpha1\nkind: Widget\nmetadata:\n  name: example\nspec:\n  color: blue\n  size: large\n",
    );
  });

  it("replaces the form with the fields of the template when another kind is chosen", async () => {
    renderPage({ objects: fakeObjects().objects });
    await choose("apps/v1 Deployment");
    await act(async () => {});
    expect(screen.getByLabelText("spec.replicas")).toBeTruthy();
    await choose("v1 Pod");
    await act(async () => {});
    expect(screen.queryByLabelText("spec.replicas")).toBeNull();
    expect(screen.getByLabelText<HTMLInputElement>("metadata.name").value).toBe("example");
  });

  it("keeps the submit form out of the YAML step, so that Enter in the form fields does not submit", async () => {
    renderPage({ objects: fakeObjects().objects });
    await choose("v1 Pod");
    await act(async () => {});
    expect(screen.getByLabelText("metadata.name").closest("form")).toBeNull();
    expect(editor().closest("form")).toBeNull();
    expect(screen.queryByRole("form", { name: "送信" })).toBeNull();
  });

  it("shows one step at a time, marks the current one, and keeps the YAML across the steps", async () => {
    renderPage({ objects: fakeObjects().objects });
    const steps = screen.getByLabelText("送信の手順");
    const current = () => steps.querySelector('[aria-current="step"]')?.textContent;
    expect(current()).toContain("YAML を書く");
    expect(nextButton().disabled).toBe(true);
    expect(screen.queryByRole("button", { name: "戻る" })).toBeNull();

    await choose("v1 Pod");
    await act(async () => {});
    fireEvent.change(editor(), { target: { value: "kind: Pod\nmetadata:\n  name: kept\n" } });
    fireEvent.click(nextButton());
    expect(current()).toContain("記録のしかたを選ぶ");
    expect(screen.queryByLabelText("マニフェスト")).toBeNull();
    const modes = screen.getByRole("radiogroup", { name: "記録のしかた" });
    expect(within(modes).getByRole<HTMLInputElement>("radio", { name: /送って記録する/ }).checked).toBe(true);
    const detailed = screen.getByRole("link", { name: "詳しく記録する関数" });
    expect(detailed.getAttribute("href")).toBe("/detailed-functions");

    fireEvent.click(nextButton());
    expect(current()).toContain("送る");
    expect(screen.queryByRole("button", { name: "次へ" })).toBeNull();
    expect(screen.queryByRole("radiogroup", { name: "記録のしかた" })).toBeNull();
    expect(sendButton()).toBeTruthy();

    fireEvent.click(screen.getByRole("button", { name: "戻る" }));
    fireEvent.click(screen.getByRole("button", { name: "戻る" }));
    expect(current()).toContain("YAML を書く");
    expect(editor().value).toBe("kind: Pod\nmetadata:\n  name: kept\n");
  });

  it("measures the overhead in place of sending once when that recording mode is chosen", async () => {
    const fake = fakeObjects();
    renderPage({ objects: fake.objects });
    await choose("v1 Pod");
    await act(async () => {});
    fireEvent.click(nextButton());
    fireEvent.click(screen.getByRole("radio", { name: /追跡のオーバーヘッドを測る/ }));
    fireEvent.click(nextButton());
    expect(screen.getByRole("form", { name: "追跡のオーバーヘッドを測る" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "送信" })).toBeNull();
    expect(fake.submitRequests).toEqual([]);
  });
});

describe("SubmitPage opened from a goal", () => {
  const object = "apiVersion: v1\nkind: Pod\nmetadata:\n  name: from-goal\n";
  const goals = (goal: { object: string }): FakeServices["goals"] => ({
    getGoal: (req) => ({ goal: { id: req.id, title: "Pod を作るまで", ...goal } }),
  });

  it("loads the YAML of the goal without the template, chooses its kind, and sends it with the goal", async () => {
    const fake = fakeObjects();
    renderPage({ objects: fake.objects, goals: goals({ object }) }, plainEditor, "/submit?goal=g1");
    const notice = await screen.findByLabelText("記録を入れるゴール");
    expect(notice.textContent).toContain("ゴール「Pod を作るまで」に入ります");
    expect(within(notice).getByRole("link", { name: "ゴールに戻る" }).getAttribute("href")).toBe("/goals/g1");
    await vi.waitFor(() => expect(editor().value).toBe(object));
    await vi.waitFor(() => expect(fake.getKindRequests.map((r) => r.kind?.kind)).toEqual(["Pod"]));
    await act(async () => {});
    // テンプレートで上書きしない。
    expect(editor().value).toBe(object);
    expect(screen.getByLabelText("種類").textContent).toBe("v1 Pod");
    toSendStep();
    fireEvent.click(sendButton());
    await screen.findByRole("region", { name: "送信の結果" });
    expect(fake.submitRequests).toMatchObject([{ operation: "create", manifest: object, goalId: "g1" }]);
  });

  it("keeps the kind unchosen when the goal has no YAML, and still sends with the goal", async () => {
    const fake = fakeObjects();
    renderPage({ objects: fake.objects, goals: goals({ object: "" }) }, plainEditor, "/submit?goal=g1");
    expect(await screen.findByLabelText("記録を入れるゴール")).toBeTruthy();
    await choose("v1 Pod");
    await vi.waitFor(() => expect(editor().value).toBe(templates.Pod));
    toSendStep();
    fireEvent.click(sendButton());
    await screen.findByRole("region", { name: "送信の結果" });
    expect(fake.submitRequests).toMatchObject([{ goalId: "g1" }]);
  });

  it("shows why the goal could not be read", async () => {
    renderPage(
      {
        objects: fakeObjects().objects,
        goals: {
          getGoal: () => {
            throw new ConnectError("goal g9", Code.NotFound);
          },
        },
      },
      plainEditor,
      "/submit?goal=g9",
    );
    expect((await screen.findByLabelText("ゴールを読めませんでした")).textContent).toContain("ゴールの取得");
  });

  it("sends without a goal when opened without one", async () => {
    const fake = fakeObjects();
    renderPage({ objects: fake.objects });
    await choose("v1 Pod");
    await act(async () => {});
    toSendStep();
    fireEvent.click(sendButton());
    await screen.findByRole("region", { name: "送信の結果" });
    expect(fake.submitRequests).toMatchObject([{ goalId: "" }]);
    expect(screen.queryByLabelText("記録を入れるゴール")).toBeNull();
  });
});
