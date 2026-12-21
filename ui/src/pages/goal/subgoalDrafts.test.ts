import { create } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import type { Step } from "../../gen/trace/v1/trace_pb";
import { TraceSchema } from "../../gen/ui/v1/ui_pb";
import { draftSubgoals, moveRange, newestTrace, rangeChoices, rangeContains } from "./subgoalDrafts";

const api = "kube-apiserver";
const kcm = "kube-controller-manager";
const sched = "kube-scheduler";

/** [ID, コンポーネント, 観測する箇所] の並びと、[元, 先] の関連付けから、トレースを作る。 */
function trace(steps: [string, string, string][], links: [string, string][], opts: { unrelated?: string[] } = {}) {
  return create(TraceSchema, {
    id: "t1",
    steps: steps.map(([id, component, probe]) => ({
      id,
      component,
      probe,
      function: `k8s.io/kubernetes/pkg/x.${probe}`,
    })),
    result: { links: links.map(([from, to]) => ({ from, to })), unrelated: opts.unrelated ?? [] },
  });
}

const described: Record<string, string> = {
  "apiserver-etcd-write": "kube-apiserver が etcd に書く。",
  "etcd-txn-recv": "etcd が Txn を受け取る。",
};
const describeStep = (s: Step) => described[s.probe] ?? "";

/**
 * Deployment（replicas 3）を作ったときの、組み込みの観測する箇所で取れる流れを短くしたもの。Pod の3つの作成は、
 * kube-apiserver と etcd のあいだで入り混じる。
 */
const deployment = trace(
  [
    ["a1", api, "apiserver-etcd-write"],
    ["e1", "etcd", "etcd-txn-recv"],
    ["e2", "etcd", "etcd-mvcc-put"],
    ["e3", "etcd", "etcd-watch-notify"],
    ["a2", api, "apiserver-etcd-watch-recv"],
    ["k1", kcm, "kcm-deployment-add-event"],
    ["k2", kcm, "kcm-workqueue-add"],
    ["k3", kcm, "kcm-deployment-sync"],
    ["k4", kcm, "kcm-replicaset-created"],
    ["a3", api, "apiserver-etcd-write"],
    ["e4", "etcd", "etcd-txn-recv"],
    ["e5", "etcd", "etcd-watch-notify"],
    ["a4", api, "apiserver-etcd-watch-recv"],
    ["k5", kcm, "kcm-replicaset-add-event"],
    ["k6", kcm, "kcm-replicaset-sync"],
    ["k7", kcm, "kcm-create-pods"],
    ["k8", kcm, "kcm-create-pods"],
    ["p1", api, "apiserver-etcd-write"],
    ["k9", kcm, "kcm-create-pods"],
    ["q1", "etcd", "etcd-txn-recv"],
    ["p2", api, "apiserver-etcd-write"],
    ["q2", "etcd", "etcd-txn-recv"],
    ["p3", api, "apiserver-etcd-write"],
    ["q3", "etcd", "etcd-txn-recv"],
    ["s1", sched, "scheduler-queue-add"],
    ["s2", sched, "scheduler-schedule-one"],
    ["s3", sched, "scheduler-bind"],
  ],
  [
    ["a1", "e1"],
    ["e1", "e2"],
    ["e2", "e3"],
    ["e3", "a2"],
    ["a2", "k1"],
    ["k1", "k2"],
    ["k2", "k3"],
    ["k3", "k4"],
    ["k4", "a3"],
    ["a3", "e4"],
    ["e4", "e5"],
    ["e5", "a4"],
    ["a4", "k5"],
    ["k5", "k6"],
    ["k6", "k7"],
    ["k7", "p1"],
    ["k8", "p2"],
    ["k9", "p3"],
    ["p1", "q1"],
    ["p2", "q2"],
    ["p3", "q3"],
    ["q1", "s1"],
    ["s1", "s2"],
    ["s2", "s3"],
  ],
);

describe("draftSubgoals", () => {
  it("splits a trace where a link crosses components, and merges the interleaved Pod writes", () => {
    const drafts = draftSubgoals(deployment, describeStep);
    expect(drafts.map((d) => [d.title, d.from, d.to])).toEqual([
      ["kube-apiserver", "a1", "a1"],
      ["kube-apiserver → etcd", "e1", "e3"],
      ["etcd → kube-apiserver", "a2", "a2"],
      ["kube-apiserver → kube-controller-manager", "k1", "k4"],
      ["kube-controller-manager → kube-apiserver", "a3", "a3"],
      ["kube-apiserver → etcd", "e4", "e5"],
      ["etcd → kube-apiserver", "a4", "a4"],
      // k9 は p1 のあとに記録されたので、範囲が続くように p1 からのかたまりに入る。
      ["kube-apiserver → kube-controller-manager", "k5", "k8"],
      ["kube-controller-manager → kube-apiserver → etcd", "p1", "q3"],
      ["etcd → kube-scheduler", "s1", "s3"],
    ]);
    // 説明は、範囲の最初のステップの観測する箇所の定義から取り、なければ「コンポーネント: 関数名」にする。
    expect(drafts[1].description).toBe("etcd が Txn を受け取る。");
    expect(drafts[3].description).toBe("kube-controller-manager: x.kcm-deployment-add-event");
  });

  it("leaves out unrelated steps and the notes of dropped events", () => {
    const t = trace(
      [
        ["a1", api, "apiserver-etcd-write"],
        ["x1", sched, "scheduler-queue-add"],
        ["e1", "etcd", "etcd-txn-recv"],
      ],
      [
        ["a1", "e1"],
        ["x1", "e1"],
      ],
      { unrelated: ["x1"] },
    );
    t.steps.push({ ...t.steps[0], id: "lost", lost: 3n });
    expect(draftSubgoals(t, describeStep).map((d) => d.title)).toEqual(["kube-apiserver", "kube-apiserver → etcd"]);
  });

  it("makes no draft from a trace without steps", () => {
    expect(draftSubgoals(trace([], []), describeStep)).toEqual([]);
  });
});

describe("rangeContains", () => {
  it("finds a step between both ends in the order of the trace", () => {
    expect(rangeContains(deployment, { from: "e1", to: "e3" }, "e2")).toBe(true);
    expect(rangeContains(deployment, { from: "e1", to: "e3" }, "a2")).toBe(false);
    expect(rangeContains(deployment, { from: "gone", to: "e3" }, "e2")).toBe(false);
  });
});

describe("adjusting a range", () => {
  const drafts = draftSubgoals(deployment, describeStep);

  it("offers the related steps from the start of the previous draft to the end of the next one", () => {
    expect(rangeChoices(deployment, drafts, 1).map((c) => c.id)).toEqual(["a1", "e1", "e2", "e3", "a2"]);
    expect(rangeChoices(deployment, drafts, 0).map((c) => [c.id, c.order])).toEqual([
      ["a1", 1],
      ["e1", 2],
      ["e2", 3],
      ["e3", 4],
    ]);
  });

  it("moves one range and keeps both ends in the order of the trace", () => {
    const moved = moveRange(deployment, drafts, 1, "e3", "a1");
    expect([moved[1].from, moved[1].to]).toEqual(["a1", "e3"]);
    expect(moved[0]).toEqual(drafts[0]);
  });
});

describe("newestTrace", () => {
  it("picks the trace sent last", () => {
    const t = (id: string, seconds: bigint, nanos = 0) => ({ id, startedAt: { seconds, nanos } });
    expect(newestTrace([t("a", 1n), t("b", 2n), t("c", 2n, 5)])?.id).toBe("c");
    expect(newestTrace([])).toBeUndefined();
  });
});
