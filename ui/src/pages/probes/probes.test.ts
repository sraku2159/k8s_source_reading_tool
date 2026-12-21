import { create } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import { describe, expect, it } from "vitest";
import { ListedProbeSchema, ProbeDefinitionSchema } from "../../gen/ui/v1/ui_pb";
import {
  canEditProbe,
  describePoint,
  describeProbeError,
  editBlockedReason,
  emptyProbeForm,
  formFromDefinition,
  notAppliedNote,
  parseProbeForm,
  pointOf,
  probeKey,
  probeLabels,
  probeLineLink,
  type ProbeForm,
} from "./probes";

const fn = "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment";

function form(patch: Partial<ProbeForm>): ProbeForm {
  return { ...emptyProbeForm(), id: "my", function: fn, stepKind: "controller-sync", ...patch };
}

describe("parseProbeForm", () => {
  it("makes an entry probe, trimming and dropping empty extract rows", () => {
    const got = parseProbeForm(
      "kube-controller-manager",
      form({
        id: " my ",
        condition: ' key != "" ',
        extract: [
          { name: " key ", expr: " key " },
          { name: "", expr: "" },
        ],
      }),
    );
    expect(got).toEqual({
      ok: true,
      definition: {
        id: "my",
        component: "kube-controller-manager",
        function: fn,
        file: "",
        line: 0n,
        return: false,
        condition: 'key != ""',
        extract: [{ name: "key", expr: "key" }],
        stepKind: "controller-sync",
        description: "",
      },
    });
  });

  it("makes return and line probes", () => {
    expect(parseProbeForm("c", form({ point: "return" }))).toMatchObject({ ok: true, definition: { return: true } });
    expect(parseProbeForm("c", form({ point: "line", file: "pkg/a.go", line: "42" }))).toMatchObject({
      ok: true,
      definition: { file: "pkg/a.go", line: 42n, return: false },
    });
  });

  it.each<[string, Partial<ProbeForm>, string]>([
    ["no ID", { id: " " }, "ID を入れてください"],
    ["ID with a space", { id: "a b" }, "ID に空白は入りません"],
    ["no function", { function: "" }, "関数の名前を入れてください"],
    ["file:line as a function", { function: "pkg/a.go:12" }, "「ファイル:行」ではなく、関数の名前を入れてください"],
    ["no step kind", { stepKind: "" }, "ステップの種類を入れてください（例: controller-sync）"],
    ["line without a file", { point: "line", line: "3" }, "行を観測するときは、ファイルを入れてください"],
    [
      "absolute file",
      { point: "line", file: "/src/a.go", line: "3" },
      "ファイルは、リポジトリからの相対パスで入れてください（例: pkg/controller/deployment/sync.go）",
    ],
    [
      "file going up",
      { point: "line", file: "pkg/../../a.go", line: "3" },
      "ファイルは、リポジトリからの相対パスで入れてください（例: pkg/controller/deployment/sync.go）",
    ],
    ["line zero", { point: "line", file: "a.go", line: "0" }, "行は 1 以上の整数で入れてください"],
    ["line not a number", { point: "line", file: "a.go", line: "3a" }, "行は 1 以上の整数で入れてください"],
    [
      "extract with only a name",
      { extract: [{ name: "key", expr: "" }] },
      "取り出す値は、名前と式の両方を入れてください",
    ],
  ])("rejects %s", (_, patch, message) => {
    expect(parseProbeForm("c", form(patch))).toEqual({ ok: false, message });
  });
});

describe("definitions in the list", () => {
  const line = create(ProbeDefinitionSchema, {
    id: "l",
    function: fn,
    file: "pkg/a.go",
    line: 42n,
    stepKind: "s",
    description: "行を観測する。",
    extract: [{ name: "key", expr: "key" }],
  });

  it("tells the point", () => {
    expect(pointOf(line)).toBe("line");
    expect(describePoint(line)).toBe("pkg/a.go の 42 行目");
    expect(describePoint(create(ProbeDefinitionSchema, { return: true }))).toBe("戻り");
    expect(describePoint(create(ProbeDefinitionSchema, {}))).toBe("入口");
  });

  it("round-trips a definition through the form", () => {
    const f = formFromDefinition(line);
    expect(f).toMatchObject({
      id: "l",
      description: "行を観測する。",
      point: "line",
      file: "pkg/a.go",
      line: "42",
      extract: [{ name: "key", expr: "key" }],
    });
    expect(parseProbeForm("kcm", f)).toMatchObject({ ok: true, definition: { id: "l", file: "pkg/a.go", line: 42n } });
    expect(formFromDefinition(create(ProbeDefinitionSchema, { id: "e" })).extract).toEqual([{ name: "", expr: "" }]);
  });

  it("labels the origin and the state", () => {
    expect(probeLabels(create(ListedProbeSchema, { removed: true }))).toEqual(["組み込み", "外している"]);
    expect(probeLabels(create(ListedProbeSchema, { added: true, replaces: true, inactive: true }))).toEqual([
      "足したもの",
      "同じ ID の組み込みの代わり",
      "定義を書いたときのコミットと今のビルドのコミットが違うので使わない",
    ]);
  });

  it("says why a probe on a line the edit version rewrote or removed cannot be edited", () => {
    const outside = create(ListedProbeSchema, {
      definition: { id: "l", file: "pkg/a.go", line: 0n },
      added: true,
      notInEdit: true,
    });
    expect(probeLabels(outside)).toEqual([
      "足したもの",
      "今のビルドに重ねた版でこの行を書き換えたか消したので使わない",
    ]);
    expect(describePoint(outside.definition!)).toBe("pkg/a.go の、書き換えた版にはない行");
    expect(canEditProbe(outside)).toBe(false);
    expect(editBlockedReason(outside)).toBe(
      "この版にない行の定義なので直せません。版のソースで行を選んで足し直してください",
    );
    const inside = create(ListedProbeSchema, { definition: { id: "l", file: "pkg/a.go", line: 42n }, added: true });
    expect(canEditProbe(inside)).toBe(true);
    expect(editBlockedReason(inside)).toBeUndefined();
  });

  it("keys a removed builtin apart from the added probe with the same ID", () => {
    const def = { id: "x" };
    expect(probeKey(create(ListedProbeSchema, { definition: def }))).not.toBe(
      probeKey(create(ListedProbeSchema, { definition: def, added: true })),
    );
  });
});

describe("messages and links", () => {
  it("explains a change that was kept but not applied", () => {
    expect(notAppliedNote("")).toBeUndefined();
    expect(notAppliedNote("agent unreachable")).toBe(
      "変更は受け付けましたが、記録の途中のトレースには反映できませんでした。次の記録から効きます（agent unreachable）",
    );
  });

  it("describes a failed action", () => {
    expect(describeProbeError("観測する箇所の追加", new ConnectError("bad symbol", Code.InvalidArgument))).toBe(
      "観測する箇所の追加に失敗しました。定義が正しくありません（invalid_argument）: bad symbol",
    );
  });

  it("links to the page with a line filled in", () => {
    expect(probeLineLink("kube-controller-manager", "pkg/a.go", 42)).toBe(
      "/components/kube-controller-manager/probes?file=pkg%2Fa.go&line=42",
    );
  });
});
