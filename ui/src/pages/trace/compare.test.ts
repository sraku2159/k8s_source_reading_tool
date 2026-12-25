import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import type { StepSchema } from "../../gen/trace/v1/trace_pb";
import { TraceSchema, type Trace } from "../../gen/ui/v1/ui_pb";
import type { StepRow } from "./traceView";
import {
  atLeastOnceKinds,
  compareRuleOf,
  compareTraces,
  differingGroups,
  groupStatus,
  isDifference,
  notComparedKinds,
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

/** traceOf で作ったステップの、並びの中の番号。 */
const numberOf = (row: StepRow | undefined) => row && Number(row.step.id.split("-").at(-1));

/** 組の pairs を [A のステップの番号, B のステップの番号, 違いか] に直す。 */
const pairsOf = (c: TraceComparison, kind: string) =>
  c.groups.find((g) => g.kind === kind)?.pairs.map((p) => [numberOf(p.a), numberOf(p.b), p.differs]);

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
        { id: "b-1", component: kcm, kind: "pod-create", time: { seconds: 5n } },
        { id: "b-2", component: "etcd", kind: "etcd-write", time: { seconds: 1n } },
        { id: "b-3", component: kcm, kind: "pod-create" },
        { id: "b-4", component: "kube-apiserver", kind: "apiserver-etcd-write" },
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
    // 同じ種類のステップは、処理の流れの順に1つずつ組にする。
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

  it("compares the controller sync repetitions and the workqueue push only as at least once", () => {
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
    expect(c.groups.every((g) => g.rule === "at-least-once" && g.a.length === 1 && g.b.length === 3)).toBe(true);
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
      [kcm, "workqueue-push"],
    ]);
    const b = traceOf("b", [
      [kcm, "controller-sync"],
      [kcm, "controller-sync"],
    ]);
    const c = compareTraces(a, b);
    expect(c.same).toBe(false);
    expect(summary(c)).toEqual([
      [kcm, "controller-sync", 1, 2, "same"],
      [kcm, "workqueue-push", 1, 0, "only-a"],
    ]);
    expect(pairsOf(c, "workqueue-push")).toEqual([[2, undefined, true]]);
  });

  it("does not compare the workqueue merging and requeueing, which pass only when a second Add comes in time (#501)", () => {
    const a = traceOf("a", [
      [kcm, "workqueue-push"],
      [kcm, "workqueue-merged"],
      [kcm, "workqueue-touch"],
    ]);
    const b = traceOf("b", [
      [kcm, "workqueue-push"],
      [kcm, "workqueue-requeue"],
      [kcm, "workqueue-requeue"],
    ]);
    const c = compareTraces(a, b);
    expect(c.same).toBe(true);
    expect(summary(c)).toEqual([
      [kcm, "workqueue-push", 1, 1, "same"],
      [kcm, "workqueue-merged", 1, 0, "not-compared"],
      [kcm, "workqueue-touch", 1, 0, "not-compared"],
      [kcm, "workqueue-requeue", 0, 2, "not-compared"],
    ]);
    // 片方だけのステップも並べるが、違いにはしない。
    expect(pairsOf(c, "workqueue-requeue")).toEqual([
      [undefined, 2, false],
      [undefined, 3, false],
    ]);
    expect(differingGroups(c)).toEqual([]);
  });

  it("counts the workqueue Add entry exactly, because it follows the changes received", () => {
    expect(compareRuleOf("workqueue-add")).toBe("count");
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

  it("does not compare the uncorrelated steps and the lost events, and counts only the steps", () => {
    const a = create(TraceSchema, {
      id: "a",
      steps: [
        { id: "a-1", component: kcm, kind: "pod-create" },
        { id: "a-2", component: "kube-scheduler", kind: "scheduler-bind" },
      ],
      losses: [{ id: "a-3", component: "etcd", count: 3n }],
      result: { uncorrelated: ["a-2"] },
    });
    // 記録の途中（result がない）なら、関連付けられなかった処理はまだ分からないが、捨てた数の知らせは比べない。
    const b = create(TraceSchema, {
      id: "b",
      steps: [{ id: "b-1", component: kcm, kind: "pod-create" }],
      losses: [{ id: "b-2", component: "etcd", count: 1n }],
    });
    const c = compareTraces(a, b);
    expect(c.same).toBe(true);
    expect(summary(c)).toEqual([[kcm, "pod-create", 1, 1, "same"]]);
    expect(pairsOf(c, "pod-create")).toEqual([[1, 1, false]]);
    expect(c.excluded).toEqual({ a: 1, b: 0 });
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

  it("does not compare a write that etcd rejected because another write came first, and counts its steps", () => {
    const write = (id: string, succeeded: string) => ({
      steps: [
        { id: `${id}-recv`, component: "etcd", kind: "etcd-receive" },
        { id: `${id}-done`, component: "etcd", kind: "etcd-receive-done", extracted: { succeeded } },
      ],
      links: [{ from: `${id}-recv`, to: `${id}-done` }],
    });
    const once = write("w1", "true");
    // 2回目の書き込みが競合で断られ、kube-apiserver が読み直して書き直した。
    const rejected = write("w2", "false");
    const a = create(TraceSchema, { id: "a", steps: once.steps, result: { links: once.links } });
    const b = create(TraceSchema, {
      id: "b",
      steps: [...rejected.steps, ...once.steps],
      result: { links: [...rejected.links, ...once.links] },
    });
    const c = compareTraces(a, b);
    expect(c.same).toBe(true);
    expect(summary(c)).toEqual([
      ["etcd", "etcd-receive", 1, 1, "same"],
      ["etcd", "etcd-receive-done", 1, 1, "same"],
    ]);
    expect(c.excluded).toEqual({ a: 0, b: 2 });
    // 断られていない書き込みが1つ多ければ、違いにする。
    const more = write("w3", "true");
    const d = create(TraceSchema, {
      id: "d",
      steps: [...once.steps, ...more.steps],
      result: { links: [...once.links, ...more.links] },
    });
    expect(compareTraces(a, d).same).toBe(false);
  });

  it("treats two traces without steps as the same shape", () => {
    const c = compareTraces(traceOf("a", []), traceOf("b", []));
    expect(c).toEqual({ same: true, groups: [], excluded: { a: 0, b: 0 } });
  });
});

describe("groupStatus", () => {
  it.each([
    [0, 2, "count", "only-b"],
    [2, 0, "at-least-once", "only-a"],
    [2, 2, "count", "same"],
    [2, 3, "count", "count-differs"],
    [1, 4, "at-least-once", "same"],
    [0, 1, "not-compared", "not-compared"],
    [3, 1, "not-compared", "not-compared"],
  ] as const)("a=%i b=%i rule=%s is %s", (a, b, rule, want) => {
    expect(groupStatus(a, b, rule)).toBe(want);
  });
});

describe("compareRuleOf", () => {
  it("does not put a kind in both sets", () => {
    expect([...atLeastOnceKinds].filter((k) => notComparedKinds.has(k))).toEqual([]);
  });

  it("gives the rule of each set, and counts the other kinds", () => {
    expect([...atLeastOnceKinds].map(compareRuleOf)).toEqual(Array(atLeastOnceKinds.size).fill("at-least-once"));
    expect([...notComparedKinds].map(compareRuleOf)).toEqual(Array(notComparedKinds.size).fill("not-compared"));
    expect(compareRuleOf("pod-create")).toBe("count");
  });
});

describe("isDifference", () => {
  it("treats only count-differs, only-a and only-b as differences", () => {
    expect((["same", "count-differs", "only-a", "only-b", "not-compared"] as const).map(isDifference)).toEqual([
      false,
      true,
      true,
      true,
      false,
    ]);
  });
});

describe("statusLabel", () => {
  it("names every status", () => {
    expect((["same", "count-differs", "only-a", "only-b", "not-compared"] as const).map(statusLabel)).toEqual([
      "同じ",
      "数が違う",
      "A だけ",
      "B だけ",
      "比べない",
    ]);
  });
});
