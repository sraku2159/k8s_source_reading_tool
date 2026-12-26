import { create } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import { describe, expect, it } from "vitest";
import { domainErrorHeader } from "../../api/failure";
import {
  ClusterProgressSchema,
  ComponentStateSchema,
  FeatureGateSettingSchema,
  FlagSettingSchema,
  GetComponentSettingsResponseSchema,
  KEPSchema,
} from "../../gen/ui/v1/ui_pb";
import {
  countEdits,
  failedRebuildStep,
  rebuildCause,
  flagPending,
  gatePending,
  groupBySection,
  kepLabel,
  mergeSettings,
  noEdits,
  pruneEdits,
  rebuildEnd,
  currentEdit,
  rebuildNotice,
  rebuildFailureText,
  settingsNotice,
} from "./settings";

const res = create(GetComponentSettingsResponseSchema, {
  flags: [
    { name: "v", default: "0", value: "2" },
    { name: "address", default: "0.0.0.0" },
    { name: "token", default: "", value: "" },
  ],
  featureGates: [
    { name: "A", default: false, enabled: true },
    { name: "B", default: true },
    { name: "C", default: false },
  ],
});

describe("mergeSettings", () => {
  it("keeps every configured value when nothing was changed", () => {
    expect(mergeSettings(res, noEdits)).toEqual({ flags: { v: "2", token: "" }, featureGates: { A: true } });
  });

  it("puts the changes over the configured values", () => {
    const got = mergeSettings(res, {
      flags: { v: "4", address: "127.0.0.1" },
      featureGates: { B: false, C: true },
    });
    expect(got).toEqual({
      flags: { v: "4", address: "127.0.0.1", token: "" },
      featureGates: { A: true, B: false, C: true },
    });
  });

  it("drops a flag whose input was cleared, and a gate set back to its default", () => {
    const got = mergeSettings(res, { flags: { v: "", token: "" }, featureGates: { A: false } });
    expect(got).toEqual({ flags: {}, featureGates: {} });
  });

  it("ignores changes to names not in the list", () => {
    expect(mergeSettings(res, { flags: { gone: "1" }, featureGates: { Gone: true } })).toEqual(
      mergeSettings(res, noEdits),
    );
  });

  it("does not change its arguments", () => {
    const edits = { flags: { v: "4" }, featureGates: { C: true } };
    mergeSettings(res, edits);
    expect(edits).toEqual({ flags: { v: "4" }, featureGates: { C: true } });
  });
});

describe("pruneEdits", () => {
  it("drops changes already applied and names not in the list, and keeps the rest", () => {
    const edits = {
      flags: { v: "2", address: "127.0.0.1", gone: "x" },
      featureGates: { A: true, B: false, Gone: true },
    };
    expect(pruneEdits(res, edits)).toEqual({ flags: { address: "127.0.0.1" }, featureGates: { B: false } });
    expect(countEdits(res, edits)).toBe(2);
  });

  it("treats a cleared input as applied when the flag uses its default", () => {
    expect(pruneEdits(res, { flags: { address: "", v: "" }, featureGates: {} }).flags).toEqual({ v: "" });
  });
});

describe("pending", () => {
  it.each([
    { name: "loaded equals the configured value", flag: { value: "2", loaded: "2" }, want: false },
    { name: "loaded differs from the configured value", flag: { value: "2", loaded: "0" }, want: true },
    { name: "loaded equals the default", flag: { loaded: "0" }, want: false },
    { name: "loaded is unknown", flag: { value: "2" }, want: false },
  ])("flag: $name", ({ flag, want }) => {
    expect(flagPending(create(FlagSettingSchema, { name: "v", default: "0", ...flag }))).toBe(want);
  });

  it.each([
    { name: "loaded equals the configured value", gate: { enabled: true, loaded: true }, want: false },
    { name: "loaded differs from the configured value", gate: { enabled: true, loaded: false }, want: true },
    { name: "loaded differs from the default", gate: { loaded: true }, want: true },
    { name: "loaded is unknown", gate: { enabled: true }, want: false },
  ])("gate: $name", ({ gate, want }) => {
    expect(gatePending(create(FeatureGateSettingSchema, { name: "A", default: false, ...gate }))).toBe(want);
  });
});

describe("groupBySection", () => {
  it("groups consecutive flags of the same section in order", () => {
    const flags = [
      { name: "a", section: "Generic flags" },
      { name: "b", section: "Generic flags" },
      { name: "c", section: "Logs flags" },
      { name: "d", section: "" },
    ].map((f) => create(FlagSettingSchema, f));
    expect(groupBySection(flags).map((g) => [g.section, g.flags.map((f) => f.name)])).toEqual([
      ["Generic flags", ["a", "b"]],
      ["Logs flags", ["c"]],
      ["", ["d"]],
    ]);
  });
});

describe("kepLabel", () => {
  it("uses the title, or the number when there is no title", () => {
    expect(kepLabel(create(KEPSchema, { number: 4222n, title: "CBOR Serializer" }))).toBe("CBOR Serializer");
    expect(kepLabel(create(KEPSchema, { number: 4222n }))).toBe("KEP-4222");
  });
});

describe("rebuildEnd", () => {
  const p = (v: Partial<{ step: string; target: string; status: string; error: string }>) =>
    create(ClusterProgressSchema, v);

  it.each([
    { name: "the component started", p: p({ step: "start", target: "etcd", status: "succeeded" }), want: { ok: true } },
    {
      name: "the rebuild failed",
      p: p({ step: "rebuild", status: "failed", error: "build etcd: exit 1" }),
      want: { ok: false, error: "build etcd: exit 1" },
    },
    { name: "another component started", p: p({ step: "start", target: "kube-apiserver", status: "succeeded" }) },
    { name: "the start began", p: p({ step: "start", target: "etcd", status: "started" }) },
    {
      name: "the build failed (the rebuild failure follows)",
      p: p({ step: "build", target: "etcd", status: "failed" }),
    },
  ])("$name", ({ p, want }) => {
    expect(rebuildEnd(p, "etcd")).toEqual(want);
  });
});

describe("error messages", () => {
  it("explains a component not built yet, an unknown component and other errors", () => {
    expect(settingsNotice(new ConnectError("not built", Code.FailedPrecondition), "etcd")).toEqual({
      text: "クラスタを起動してビルドすると、設定値を読めます。起動中なのにこの表示になるときは、全体図に理由が出ています。",
      detail: "",
    });
    expect(settingsNotice(new ConnectError("no", Code.NotFound), "foo")).toEqual({
      text: "設定値の取得に失敗しました。foo は定義にないコンポーネントです。",
      detail: "[not_found] no",
    });
    expect(settingsNotice(new Error("boom"), "etcd")).toEqual({
      text: "設定値の取得に失敗しました。原因は「元の誤りを見る」で確かめてください。",
      detail: "[unknown] boom",
    });
    expect(
      settingsNotice(
        new ConnectError("attach", Code.FailedPrecondition, { [domainErrorHeader]: "tracefs-missing" }),
        "etcd",
      ),
    ).toEqual({
      text: "設定値の取得に失敗しました。コンポーネントのコンテナに tracefs がないため、追跡を取り付けられません。",
      detail: "[failed_precondition] attach",
    });
  });

  it("explains another operation in progress", () => {
    expect(rebuildNotice(new ConnectError("busy", Code.Aborted))).toEqual({
      text: "ビルドし直しに失敗しました。別の操作が進行中です。終わってから、もう一度ビルドしてください。",
      detail: "[aborted] busy",
    });
    expect(rebuildNotice(new ConnectError("boom", Code.Internal))).toEqual({
      text: "ビルドし直しに失敗しました。原因は「元の誤りを見る」で確かめてください。",
      detail: "[internal] boom",
    });
  });

  it("explains failed_precondition differently when an edit is layered on the build", () => {
    expect(rebuildNotice(new ConnectError("no store", Code.FailedPrecondition), { withEdit: true })).toEqual({
      text: "ビルドし直しに失敗しました。まだビルドしていないか、書き換えのバージョンを置く場所がありません。",
      detail: "[failed_precondition] no store",
    });
  });

  it("explains why the start cannot be recorded", () => {
    expect(rebuildNotice(new ConnectError("no tracer", Code.FailedPrecondition), { record: true })).toEqual({
      text: "ビルドし直しに失敗しました。まだビルドしていないか、トレースを記録する準備がありません。",
      detail: "[failed_precondition] no tracer",
    });
    expect(rebuildNotice(new ConnectError("t1", Code.AlreadyExists), { record: true })).toEqual({
      text: "ビルドし直しに失敗しました。別のトレースを記録しています。その記録を終えるか、「起動を最初から記録する」を外してから、もう一度ビルドしてください。",
      detail: "[already_exists] t1",
    });
  });
});

describe("currentEdit", () => {
  it("returns the version layered on the component, or empty", () => {
    const states = [
      create(ComponentStateSchema, { component: "etcd", state: "running" }),
      create(ComponentStateSchema, { component: "kube-apiserver", state: "running", edit: "e7" }),
    ];
    expect(currentEdit(states, "kube-apiserver")).toBe("e7");
    expect(currentEdit(states, "etcd")).toBe("");
    expect(currentEdit(states, "kube-scheduler")).toBe("");
  });
});

describe("the step a rebuild failed at", () => {
  const progress = (step: string, target: string, status = "failed") =>
    create(ClusterProgressSchema, { step, target, status, error: "x" });

  it("is the build or the start of the component", () => {
    expect(failedRebuildStep(progress("build", "etcd"), "etcd")).toBe("build");
    expect(failedRebuildStep(progress("start", "etcd"), "etcd")).toBe("start");
    expect(failedRebuildStep(progress("start", "etcd", "succeeded"), "etcd")).toBeUndefined();
    expect(failedRebuildStep(progress("start", "kube-proxy"), "etcd")).toBeUndefined();
    expect(failedRebuildStep(progress("rebuild", ""), "etcd")).toBeUndefined();
  });

  it.each([
    ["build", { buildError: "exit status 1" }, "build"],
    // ビルドの前の用意で失敗すると、ビルドの失敗は状態に残らない。
    ["build", {}, undefined],
    ["start", { process: "failed", failure: { reason: "exited" } }, "start"],
    // 前のプロセスを止め終えられないときは、起動の手順が失敗しても、新しいプロセスの失敗はない。
    ["start", { process: "shutting-down", reason: "not stopped" }, "stop"],
    ["start", { process: "running" }, undefined],
  ] as const)("after a failed %s of %j, the cause is read from %s", (step, state, want) => {
    expect(rebuildCause(step, create(ComponentStateSchema, state))).toBe(want);
  });

  it("decides what is told, so that a failed start does not read as unchanged settings", () => {
    expect(rebuildFailureText("build")).toContain("ビルドに失敗しました");
    expect(rebuildFailureText("start")).toContain("ビルドは終わりましたが、起動し直せませんでした");
    expect(rebuildFailureText("start")).toContain("最後のビルドの指定として残っています");
    expect(rebuildFailureText(undefined)).toContain("ビルドし直しに失敗しました");
  });
});
