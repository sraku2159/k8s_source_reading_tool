import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { useState } from "react";
import { afterEach, describe, expect, it } from "vitest";
import { PlainYamlEditor } from "../../testing/PlainYamlEditor";
import { UiProvider } from "../../ui/UiProvider";
import { ManifestForm } from "./ManifestForm";
import type { JsonSchema } from "./schema";

afterEach(cleanup);

/** Deployment のスキーマのうち、テストに使う部分。 */
const schema: JsonSchema = {
  type: "object",
  required: ["apiVersion", "kind"],
  properties: {
    apiVersion: { type: "string" },
    kind: { type: "string" },
    metadata: {
      type: "object",
      properties: { name: { type: "string" }, labels: { type: "object" }, annotations: { type: "object" } },
    },
    spec: {
      type: "object",
      properties: {
        replicas: { type: "integer", description: "Number of desired pods." },
        paused: { type: "boolean" },
        minReadySeconds: { type: "integer", default: 10 },
        template: {
          type: "object",
          properties: {
            spec: {
              type: "object",
              properties: {
                restartPolicy: { type: "string", enum: ["Always", "OnFailure", "Never"] },
                containers: {
                  type: "array",
                  items: {
                    type: "object",
                    required: ["name"],
                    properties: {
                      name: { type: "string" },
                      image: { type: "string", description: "Container image name." },
                      ports: {
                        type: "array",
                        items: { type: "object", properties: { containerPort: { type: "integer" } } },
                      },
                    },
                  },
                },
              },
            },
          },
        },
      },
    },
  },
};

const deployment = `apiVersion: apps/v1
kind: Deployment
metadata:
  name: web # 名前
  labels:
    app: web
spec:
  replicas: 3
  template:
    spec:
      containers:
      - name: web
        image: nginx:1.27
`;

/** YAML のエディタ（textarea）とフォームが、1つの YAML を共有する。 */
function Harness({ initial }: { initial: string }) {
  const [text, setText] = useState(initial);
  return (
    <UiProvider>
      <PlainYamlEditor label="マニフェスト" value={text} onChange={setText} />
      <ManifestForm label="フォーム" value={text} onChange={setText} schema={schema} />
    </UiProvider>
  );
}

const yaml = () => screen.getByLabelText<HTMLTextAreaElement>("マニフェスト").value;
const field = (path: string) => screen.getByLabelText<HTMLInputElement>(path);
const setYaml = (text: string) => fireEvent.change(screen.getByLabelText("マニフェスト"), { target: { value: text } });

/** where に足すフィールドの一覧を開いて返す。 */
async function openFields(where: string): Promise<HTMLElement> {
  fireEvent.click(screen.getByRole("button", { name: new RegExp(`^${where} にフィールドを足す`) }));
  return screen.findByRole("listbox", { name: "足すフィールドを探す" });
}
const optionNames = (list: HTMLElement) =>
  within(list)
    .queryAllByRole("option")
    .map((o) => o.getAttribute("aria-label"));
async function addField(where: string, name: string) {
  fireEvent.click(within(await openFields(where)).getByRole("option", { name }));
  await waitFor(() => expect(screen.queryByRole("listbox")).toBeNull());
}

describe("ManifestForm", () => {
  it("shows the fields in the YAML with their values and descriptions", () => {
    render(<Harness initial={deployment} />);
    expect(field("metadata.name").value).toBe("web");
    expect(field("spec.replicas").value).toBe("3");
    expect(field("spec.replicas").type).toBe("number");
    expect(field("spec.template.spec.containers[0].image").value).toBe("nginx:1.27");
    expect(field("metadata.labels.app").value).toBe("web");
    expect(field("spec.replicas").closest("label")?.title).toBe("Number of desired pods.");
  });

  it("reflects a form change into the YAML, keeping the rest and the comments", () => {
    render(<Harness initial={deployment} />);
    fireEvent.change(field("spec.replicas"), { target: { value: "5" } });
    expect(yaml()).toBe(deployment.replace("replicas: 3", "replicas: 5"));
    fireEvent.change(field("spec.template.spec.containers[0].image"), { target: { value: "httpd:2.4" } });
    expect(yaml()).toBe(deployment.replace("replicas: 3", "replicas: 5").replace("nginx:1.27", "httpd:2.4"));
    fireEvent.change(field("metadata.name"), { target: { value: "api" } });
    expect(yaml()).toContain("  name: api # 名前\n");
  });

  it("reflects a YAML change into the form", () => {
    render(<Harness initial={deployment} />);
    setYaml(deployment.replace("replicas: 3", "replicas: 7").replace("nginx:1.27", "redis:7"));
    expect(field("spec.replicas").value).toBe("7");
    expect(field("spec.template.spec.containers[0].image").value).toBe("redis:7");
    setYaml(`${deployment}  paused: true\n`);
    expect(field("spec.paused").checked).toBe(true);
    setYaml(deployment.replace("  replicas: 3\n", ""));
    expect(screen.queryByLabelText("spec.replicas")).toBeNull();
  });

  it("keeps the YAML while it cannot be read, and syncs again once it can", () => {
    render(<Harness initial={deployment} />);
    const broken = deployment.replace("replicas: 3", "replicas: [3");
    setYaml(broken);
    const status = screen.getByRole("status");
    expect(status.textContent).toMatch(
      /^YAML を読めないので、フォームと同期できません。\d+行目の近く: .+YAML を直すと同期します。/,
    );
    // 元のエラー（英語）は、開くまで見せない。
    expect(
      within(status)
        .getByText(/at line/)
        .closest("details")?.open,
    ).toBe(false);
    expect(screen.queryByLabelText("spec.replicas")).toBeNull();
    expect(yaml()).toBe(broken);

    setYaml(deployment.replace("replicas: 3", "replicas: 4"));
    expect(screen.queryByRole("status")).toBeNull();
    expect(field("spec.replicas").value).toBe("4");
  });

  it("says it cannot edit a YAML whose root is not an object", () => {
    render(<Harness initial={"- a\n"} />);
    expect(screen.getByRole("status").textContent).toBe(
      "YAML の一番上がオブジェクトでないので、フォームでは編集できません",
    );
  });

  it("does not write a number until the text is one, and shows the YAML's value again on blur", () => {
    render(<Harness initial={deployment} />);
    const replicas = field("spec.replicas");
    fireEvent.change(replicas, { target: { value: "" } });
    expect(replicas.value).toBe("");
    expect(yaml()).toBe(deployment);
    fireEvent.change(replicas, { target: { value: "1.5" } });
    expect(yaml()).toBe(deployment);
    fireEvent.blur(replicas);
    expect(replicas.value).toBe("3");
  });

  it("adds a field chosen from the schema, with its default or an empty value", async () => {
    render(<Harness initial={deployment} />);
    expect(optionNames(await openFields("spec"))).toEqual(["paused", "minReadySeconds"]);
    fireEvent.click(screen.getByRole("option", { name: "minReadySeconds" }));
    await waitFor(() => expect(screen.queryByRole("listbox")).toBeNull());
    expect(yaml()).toContain("  replicas: 3\n  template:\n");
    expect(yaml()).toMatch(/\n {2}minReadySeconds: 10\n$/);
    expect(field("spec.minReadySeconds").value).toBe("10");

    await addField("spec.template.spec", "restartPolicy");
    expect(yaml()).toContain("      restartPolicy: Always\n");
  });

  it("shows what each field is for, with its type, before one is chosen, and finds fields by those words", async () => {
    render(<Harness initial={"apiVersion: apps/v1\nspec: {}\n"} />);
    // 足せるフィールドの数は、一覧を開く前にボタンで分かる。
    expect(screen.getByRole("button", { name: "spec にフィールドを足す（あと 4 個）" })).toBeTruthy();
    const list = await openFields("spec");
    const replicas = within(list).getByRole("option", { name: "replicas" });
    expect(replicas.textContent).toContain("integer");
    expect(replicas.textContent).toContain("Number of desired pods.");
    // 説明のないフィールドには、説明がないと書く。
    expect(within(list).getByRole("option", { name: "paused" }).textContent).toContain("説明はありません。");

    fireEvent.change(screen.getByRole("combobox", { name: "足すフィールドを探す" }), { target: { value: "desired" } });
    expect(optionNames(list)).toEqual(["replicas"]);
    expect(screen.getByRole("note", { name: "replicas の説明" }).textContent).toContain("Number of desired pods.");
  });

  it("marks the required fields that are missing, and puts them first", async () => {
    render(<Harness initial={"apiVersion: apps/v1\n"} />);
    const list = await openFields("一番上");
    expect(optionNames(list)).toEqual(["kind", "metadata", "spec"]);
    expect(within(list).getByRole("option", { name: "kind" }).textContent).toContain("必須");
    expect(within(list).getByRole("option", { name: "spec" }).textContent).not.toContain("必須");
  });

  it("shows the descriptions of the fields already in the YAML without a hover", () => {
    render(<Harness initial={deployment} />);
    const form = screen.getByRole("region", { name: "フォーム" });
    expect(within(form).getByText("Number of desired pods.")).toBeTruthy();
    expect(within(form).getByText("Container image name.")).toBeTruthy();
  });

  it("chooses a value from the options of an enum, and toggles a boolean", () => {
    render(<Harness initial={`${deployment}      restartPolicy: Never\n  paused: false\n`} />);
    const policy = screen.getByLabelText<HTMLSelectElement>("spec.template.spec.restartPolicy");
    expect(within(policy).getByRole<HTMLOptionElement>("option", { name: "Never" }).selected).toBe(true);
    fireEvent.change(policy, {
      target: { value: within(policy).getByRole<HTMLOptionElement>("option", { name: "OnFailure" }).value },
    });
    expect(yaml()).toContain("      restartPolicy: OnFailure\n");
    fireEvent.click(field("spec.paused"));
    expect(yaml()).toContain("  paused: true\n");
  });

  it("adds and removes array items and fields", () => {
    render(<Harness initial={deployment} />);
    fireEvent.click(screen.getByRole("button", { name: "spec.template.spec.containers に要素を足す" }));
    expect(yaml()).toContain('      - name: web\n        image: nginx:1.27\n      - name: ""\n');
    // 必須の name は、足したときから入っている。
    fireEvent.change(field("spec.template.spec.containers[1].name"), { target: { value: "sidecar" } });
    expect(yaml()).toContain("      - name: sidecar\n");

    fireEvent.click(screen.getByRole("button", { name: "spec.template.spec.containers[0] を消す" }));
    expect(field("spec.template.spec.containers[0].name").value).toBe("sidecar");
    fireEvent.click(screen.getByRole("button", { name: "metadata.labels を消す" }));
    expect(yaml()).not.toContain("labels");
  });

  it("adds a key to a map without fixed fields, such as labels", () => {
    render(<Harness initial={deployment} />);
    const key = screen.getByLabelText("metadata.labels に足すキー");
    const add = screen.getByRole<HTMLButtonElement>("button", { name: "metadata.labels にキーを足す" });
    fireEvent.change(key, { target: { value: "app" } });
    expect(add.disabled).toBe(true);
    fireEvent.change(key, { target: { value: "tier" } });
    fireEvent.click(add);
    fireEvent.change(field("metadata.labels.tier"), { target: { value: "front" } });
    expect(yaml()).toContain("  labels:\n    app: web\n    tier: front\n");
  });

  it("keeps label values that look like numbers as strings", () => {
    render(<Harness initial={'metadata:\n  labels:\n    version: "1"\n'} />);
    fireEvent.change(field("metadata.labels.version"), { target: { value: "2" } });
    expect(yaml()).toBe('metadata:\n  labels:\n    version: "2"\n');
  });

  it("builds an object from an empty YAML", async () => {
    render(<Harness initial="" />);
    await addField("一番上", "apiVersion");
    fireEvent.change(field("apiVersion"), { target: { value: "apps/v1" } });
    expect(yaml()).toBe("apiVersion: apps/v1\n");
  });

  it("says why an edit could not be applied, until the YAML changes", () => {
    render(<Harness initial={"metadata: &m\n  name: a\nspec:\n  template:\n    metadata: *m\n"} />);
    fireEvent.change(field("spec.template.metadata.name"), { target: { value: "b" } });
    expect(screen.getByRole("alert").textContent).toMatch(/^フォームの変更を YAML に反映できませんでした/);
    setYaml("metadata:\n  name: a\n");
    expect(screen.queryByRole("alert")).toBeNull();
  });
});
