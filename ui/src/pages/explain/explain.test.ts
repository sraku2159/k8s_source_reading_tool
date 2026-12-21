import { describe, expect, it } from "vitest";
import {
  definitionFound,
  definitionUrl,
  explainTabs,
  fieldEntries,
  fieldTypeLabel,
  groupReferences,
  relatedDescription,
  relatedNotSearched,
} from "./explain";

describe("explainTabs", () => {
  it("フィールドの木があればフィールドのタブも出す", () => {
    expect(explainTabs(true)).toEqual(["overview", "definition", "fields", "related", "usage"]);
    expect(explainTabs(false)).toEqual(["overview", "definition", "related", "usage"]);
  });
});

describe("definitionUrl", () => {
  it("コンポーネントのソースコードのページで、ファイルの行を開く", () => {
    expect(definitionUrl("kube-apiserver", { path: "pkg/features/kube_features.go", line: 30 })).toBe(
      "/components/kube-apiserver/code?dir=pkg%2Ffeatures&file=pkg%2Ffeatures%2Fkube_features.go&line=30",
    );
  });
});

describe("definitionFound", () => {
  it("位置の並びを候補にし、欠けた位置は除く", () => {
    expect(definitionFound("kubelet", [{ path: "a.go", line: 3n }, undefined])).toEqual({
      state: "found",
      component: "kubelet",
      links: [{ path: "a.go", line: 3 }],
    });
  });
});

describe("fieldTypeLabel", () => {
  it("配列は要素の型に [] を付け、型がいくつかあれば | でつなぐ", () => {
    expect(fieldTypeLabel({ type: "array", items: { type: "string" } })).toBe("string[]");
    expect(fieldTypeLabel({ type: "array" })).toBe("any[]");
    expect(fieldTypeLabel({ type: ["integer", "string"] })).toBe("integer | string");
    expect(fieldTypeLabel({})).toBe("");
  });
});

describe("fieldEntries", () => {
  it("フィールドを名前の順に並べ、必須かどうかと、配列の要素の子を持つ", () => {
    const entries = fieldEntries({
      type: "object",
      required: ["spec"],
      properties: {
        spec: {
          type: "object",
          description: "望む状態",
          properties: {
            containers: { type: "array", items: { type: "object", properties: { name: { type: "string" } } } },
          },
        },
        apiVersion: { type: "string" },
      },
    });
    expect(entries.map((e) => [e.path, e.required])).toEqual([
      ["apiVersion", false],
      ["spec", true],
    ]);
    const spec = entries[1];
    expect(spec.description).toBe("望む状態");
    expect(spec.children.map((c) => [c.path, c.type])).toEqual([["spec.containers", "object[]"]]);
    expect(spec.children[0].children.map((c) => c.path)).toEqual(["spec.containers[].name"]);
  });
});

describe("groupReferences", () => {
  it("並びの順のまま、続く同じディレクトリの箇所をまとめる", () => {
    const at = (path: string, line: number) => ({ path, line, function: "" });
    expect(groupReferences([at("a/x.go", 1), at("a/y.go", 2), at("b/z.go", 3)])).toEqual([
      { dir: "a", items: [at("a/x.go", 1), at("a/y.go", 2)] },
      { dir: "b", items: [at("b/z.go", 3)] },
    ]);
    expect(groupReferences([])).toEqual([]);
  });
});

describe("relatedDescription", () => {
  it("何を探した結果かを、名前の種類ごとに書く", () => {
    expect(relatedDescription({ type: "kind", name: "Pod" }, "kube-apiserver")).toMatch(
      /^kube-apiserver を最後にビルドしたときの参照先のソースで、Pod の informer を取り出している箇所/,
    );
    expect(relatedDescription({ type: "featureGate", name: "X" }, "kubelet")).toContain("Enabled(features.X)");
    expect(relatedDescription({ type: "flag", name: "max-pods" }, "kubelet")).toContain("--max-pods の値を入れる変数");
  });
  it("探さなかった理由を、名前の種類ごとに書く", () => {
    expect(relatedNotSearched({ type: "kind", name: "Widget" })).toContain("CRD は Go の型がない");
    expect(relatedNotSearched({ type: "flag", name: "v" })).toContain("--v の値を入れる変数");
  });
});
