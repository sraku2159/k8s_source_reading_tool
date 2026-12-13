import { Code, ConnectError } from "@connectrpc/connect";
import { act, cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { afterEach, describe, expect, it } from "vitest";
import { ApiProvider } from "../../api/ApiProvider";
import type { GetKindRequest, SubmitObjectRequest } from "../../gen/ui/v1/ui_pb";
import { createFakeTransport, type FakeServices } from "../../testing/fakeApi";
import { PlainYamlEditor } from "../../testing/PlainYamlEditor";
import { SubmitPage } from "./SubmitPage";
import { YamlEditorProvider, type RenderYamlEditor, type YamlEditorProps } from "./YamlEditor";

afterEach(cleanup);

const plainEditor: RenderYamlEditor = (props) => <PlainYamlEditor {...props} />;

function renderPage(services: FakeServices, editor: RenderYamlEditor = plainEditor) {
  return render(
    <ApiProvider transport={createFakeTransport(services)}>
      <YamlEditorProvider render={editor}>
        <MemoryRouter>
          <SubmitPage />
        </MemoryRouter>
      </YamlEditorProvider>
    </ApiProvider>,
  );
}

const kinds = [
  { group: "apps", version: "v1", kind: "Deployment" },
  { group: "", version: "v1", kind: "Pod" },
  { group: "example.com", version: "v1alpha1", kind: "Widget" },
];

const templates: Record<string, string> = {
  Pod: "apiVersion: v1\nkind: Pod\nmetadata:\n  name: example\n",
  Deployment: "apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: example\n",
  Widget: "apiVersion: example.com/v1alpha1\nkind: Widget\nmetadata:\n  name: example\n",
};

/** 種類の一覧とテンプレートを返す偽の ObjectService。受けた GetKind と SubmitObject の要求を覚える。 */
function fakeObjects(submit: FakeServices["objects"] = {}) {
  const getKindRequests: GetKindRequest[] = [];
  const submitRequests: SubmitObjectRequest[] = [];
  const objects: FakeServices["objects"] = {
    listKinds: () => ({ kinds }),
    getKind: (req) => {
      getKindRequests.push(req);
      return {
        template: templates[req.kind?.kind ?? ""] ?? "",
        schema: {
          type: "object",
          fields: [{ name: "kind", type: "string", description: "Kind is a string value.", required: true }],
        },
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

async function choose(label: string) {
  const select = await screen.findByLabelText("種類");
  const option = within(select).getByRole<HTMLOptionElement>("option", { name: label });
  fireEvent.change(select, { target: { value: option.value } });
}

describe("SubmitPage", () => {
  it("lists the kinds, core ones by their version only, in the order of their labels", async () => {
    renderPage({ objects: fakeObjects().objects });
    const select = await screen.findByLabelText("種類");
    const names = within(select)
      .getAllByRole("option")
      .map((o) => o.textContent);
    expect(names).toEqual(["種類を選んでください", "apps/v1 Deployment", "example.com/v1alpha1 Widget", "v1 Pod"]);
    expect(screen.queryByLabelText("マニフェスト")).toBeNull();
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

  it("submits as create unless another operation is chosen, and can delete", async () => {
    const fake = fakeObjects();
    renderPage({ objects: fake.objects });
    await choose("v1 Pod");
    await act(async () => {});
    fireEvent.click(screen.getByRole("button", { name: "送信" }));
    await screen.findByText("作成しました");
    fireEvent.click(screen.getByLabelText("削除"));
    fireEvent.click(screen.getByRole("button", { name: "送信" }));
    await screen.findByText("削除しました");
    expect(fake.submitRequests.map((r) => r.operation)).toEqual(["create", "delete"]);
    expect(fake.submitRequests[0].manifest).toBe(templates.Pod);
  });

  it("does not submit an empty YAML", async () => {
    renderPage({ objects: fakeObjects().objects });
    await choose("v1 Pod");
    await act(async () => {});
    fireEvent.change(editor(), { target: { value: "  \n" } });
    expect(screen.getByRole<HTMLButtonElement>("button", { name: "送信" }).disabled).toBe(true);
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
    fireEvent.click(screen.getByRole("button", { name: "送信" }));
    expect((await screen.findByLabelText("送信の失敗")).textContent).toBe(
      '送信に失敗しました。同じ名前のオブジェクトがすでにあります（already_exists）: pods "web" already exists',
    );
    expect(screen.getByRole<HTMLButtonElement>("button", { name: "送信" }).disabled).toBe(false);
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
      "種類の一覧の取得に失敗しました。クラスタの準備ができていません。クラスタを起動してから試してください（failed_precondition）: cluster is not running",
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
      'テンプレートの取得に失敗しました。対象が見つかりません（not_found）: no kind "v1 Pod"',
    );
  });
});
