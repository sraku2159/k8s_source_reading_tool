import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import type { StepSchema } from "../../gen/trace/v1/trace_pb";
import { TraceSchema, type Trace } from "../../gen/ui/v1/ui_pb";
import {
  atLeastOnceKinds,
  compareTraces,
  differingGroups,
  groupStatus,
  statusLabel,
  type TraceComparison,
} from "./compare";

type StepInit = MessageInitShape<typeof StepSchema>;

const kcm = "kube-controller-manager";

/** [コンポーネント, 種類] の並びから、完了したトレースを作る。ステップの ID は「トレースの ID-番号」。 */
function traceOf(id: string, kinds: readonly [string, string][]): Trace {
  const steps: StepInit[] = kinds.map(([component, kind], i) => ({ id: `${id}-${i + 1}`, component, kind }));
  return create(TraceSchema, { id, steps, result: {} });
}

/** 組ごとの [コンポーネント, 種類, A の数, B の数, 結果]。 */
const summary = (c: TraceComparison) => c.groups.map((g) => [g.component, g.kind, g.a.length, g.b.length, g.status]);

/** 組の pairs を [A のステップの番号, B のステップの番号, 違いか] に直す。 */
const pairsOf = (c: TraceComparison, kind: string) =>
  c.groups.find((g) => g.kind === kind)?.pairs.map((p) => [p.a?.order, p.b?.order, p.differs]);

describe("compareTraces", () => {
  it("treats traces with the same counts per component and kind as the same shape, ignoring IDs, times and order", () => {
    const a = traceOf("a", [
      ["kube-apiserver", "apiserver-etcd-write"],
      ["etcd", "etcd-write"],
      [kcm, "pod-create"],
      [kcm, "pod-create"],
    ]);
    // 順序を入れ替え、時刻を付けても同じ形。
    const b = create(TraceSchema, {
      id: "b",
      steps: [
        { id: "x", component: kcm, kind: "pod-create", time: { seconds: 5n } },
        { id: "y", component: "etcd", kind: "etcd-write", time: { seconds: 1n } },
        { id: "z", component: kcm, kind: "pod-create" },
        { id: "w", component: "kube-apiserver", kind: "apiserver-etcd-write" },
      ],
      result: {},
    });
    const c = compareTraces(a, b);
    expect(c.same).toBe(true);
    expect(summary(c)).toEqual([
      ["kube-apiserver", "apiserver-etcd-write", 1, 1, "same"],
      ["etcd", "etcd-write", 1, 1, "same"],
      [kcm, "pod-create", 2, 2, "same"],
    ]);
    // 同じ種類のステップは、記録した順に1つずつ組にする。
    expect(pairsOf(c, "pod-create")).toEqual([
      [3, 1, false],
      [4, 3, false],
    ]);
    expect(differingGroups(c)).toEqual([]);
  });

  it("finds the kinds whose counts differ, and marks the extra steps on one side", () => {
    // 要件の受入条件の例: replicas だけを変えた Deployment（2 と 3）。
    const a = traceOf("a", [
      [kcm, "pod-create"],
      [kcm, "pod-create"],
      ["kube-scheduler", "scheduler-binder-bind"],
      ["kube-scheduler", "scheduler-binder-bind"],
    ]);
    const b = traceOf("b", [
      [kcm, "pod-create"],
      [kcm, "pod-create"],
      [kcm, "pod-create"],
      ["kube-scheduler", "scheduler-binder-bind"],
      ["kube-scheduler", "scheduler-binder-bind"],
      ["kube-scheduler", "scheduler-binder-bind"],
    ]);
    const c = compareTraces(a, b);
    expect(c.same).toBe(false);
    expect(summary(c)).toEqual([
      [kcm, "pod-create", 2, 3, "count-differs"],
      ["kube-scheduler", "scheduler-binder-bind", 2, 3, "count-differs"],
    ]);
    expect(pairsOf(c, "pod-create")).toEqual([
      [1, 1, false],
      [2, 2, false],
      [undefined, 3, true],
    ]);
    expect(differingGroups(c).map((g) => g.kind)).toEqual(["pod-create", "scheduler-binder-bind"]);
  });

  it("compares the controller sync repetitions and the workqueue processing only as at least once", () => {
    const repeated = [...atLeastOnceKinds];
    const a = traceOf(
      "a",
      repeated.map((k) => [kcm, k]),
    );
    const b = traceOf(
      "b",
      repeated.flatMap((k): [string, string][] => [
        [kcm, k],
        [kcm, k],
        [kcm, k],
      ]),
    );
    const c = compareTraces(a, b);
    expect(c.same).toBe(true);
    expect(c.groups.every((g) => g.atLeastOnce && g.a.length === 1 && g.b.length === 3)).toBe(true);
    // 繰り返しの回数の差は、片方だけのステップとして並べるが、違いにはしない。
    expect(pairsOf(c, "controller-sync")).toEqual([
      [1, 1, false],
      [undefined, 2, false],
      [undefined, 3, false],
    ]);
  });

  it("still finds an at-least-once kind that is missing on one side", () => {
    const a = traceOf("a", [
      [kcm, "controller-sync"],
      [kcm, "workqueue-requeue"],
    ]);
    const b = traceOf("b", [
      [kcm, "controller-sync"],
      [kcm, "controller-sync"],
    ]);
    const c = compareTraces(a, b);
    expect(c.same).toBe(false);
    expect(summary(c)).toEqual([
      [kcm, "controller-sync", 1, 2, "same"],
      [kcm, "workqueue-requeue", 1, 0, "only-a"],
    ]);
    expect(pairsOf(c, "workqueue-requeue")).toEqual([[2, undefined, true]]);
  });

  it("counts the workqueue Add entry exactly, because it follows the changes received", () => {
    expect(atLeastOnceKinds.has("workqueue-add")).toBe(false);
    const a = traceOf("a", [[kcm, "workqueue-add"]]);
    const b = traceOf("b", [
      [kcm, "workqueue-add"],
      [kcm, "workqueue-add"],
    ]);
    expect(summary(compareTraces(a, b))).toEqual([[kcm, "workqueue-add", 1, 2, "count-differs"]]);
  });

  it("separates the same kind of different components, and puts the groups only in B after those in A", () => {
    const a = traceOf("a", [
      ["etcd", "etcd-write"],
      ["kube-apiserver", "apiserver-etcd-write"],
    ]);
    const b = traceOf("b", [
      ["kube-scheduler", "scheduler-bind"],
      ["kube-apiserver", "apiserver-etcd-write"],
      ["other", "etcd-write"],
    ]);
    expect(summary(compareTraces(a, b))).toEqual([
      ["etcd", "etcd-write", 1, 0, "only-a"],
      ["kube-apiserver", "apiserver-etcd-write", 1, 1, "same"],
      ["kube-scheduler", "scheduler-bind", 0, 1, "only-b"],
      ["other", "etcd-write", 0, 1, "only-b"],
    ]);
  });

  it("does not compare the uncorrelated steps and the dropped events, and counts them", () => {
    const a = create(TraceSchema, {
      id: "a",
      steps: [
        { id: "s1", component: kcm, kind: "pod-create" },
        { id: "s2", component: "kube-scheduler", kind: "scheduler-bind" },
        { id: "s3", component: "etcd", lost: 3n },
      ],
      result: { uncorrelated: ["s2", "s3"] },
    });
    // 記録の途中（result がない）なら、関連付けられなかった処理はまだ分からないが、捨てたイベントは比べない。
    const b = create(TraceSchema, {
      id: "b",
      steps: [
        { id: "t1", component: kcm, kind: "pod-create" },
        { id: "t2", component: "etcd", lost: 1n },
      ],
    });
    const c = compareTraces(a, b);
    expect(c.same).toBe(true);
    expect(summary(c)).toEqual([[kcm, "pod-create", 1, 1, "same"]]);
    // 比べたステップの番号は、トレースのページと同じ記録した順の番号。
    expect(pairsOf(c, "pod-create")).toEqual([[1, 1, false]]);
    expect(c.excluded).toEqual({ a: 2, b: 1 });
  });

  it("does not compare the steps unrelated to the submitted data, and counts them", () => {
    const a = create(TraceSchema, {
      id: "a",
      steps: [
        { id: "s1", component: kcm, kind: "pod-create" },
        { id: "s2", component: kcm, kind: "lease-renew" },
      ],
      result: { unrelated: ["s2"] },
    });
    const b = traceOf("b", [[kcm, "pod-create"]]);
    const c = compareTraces(a, b);
    expect(c.same).toBe(true);
    expect(summary(c)).toEqual([[kcm, "pod-create", 1, 1, "same"]]);
    expect(c.excluded).toEqual({ a: 1, b: 0 });
  });

  it("treats two traces without steps as the same shape", () => {
    const c = compareTraces(traceOf("a", []), traceOf("b", []));
    expect(c).toEqual({ same: true, groups: [], excluded: { a: 0, b: 0 } });
  });
});

describe("groupStatus", () => {
  it.each([
    [0, 2, false, "only-b"],
    [2, 0, true, "only-a"],
    [2, 2, false, "same"],
    [2, 3, false, "count-differs"],
    [1, 4, true, "same"],
  ] as const)("a=%i b=%i atLeastOnce=%s is %s", (a, b, atLeastOnce, want) => {
    expect(groupStatus(a, b, atLeastOnce)).toBe(want);
  });
});

describe("statusLabel", () => {
  it("names every status", () => {
    expect((["same", "count-differs", "only-a", "only-b"] as const).map(statusLabel)).toEqual([
      "同じ",
      "数が違う",
      "A だけ",
      "B だけ",
    ]);
  });
});
