import { create } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import type { Step } from "../../gen/trace/v1/trace_pb";
import { TraceSchema } from "../../gen/ui/v1/ui_pb";
import { draftSubgoals, moveRange, newestTrace, rangeChoices } from "./subgoalDrafts";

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
 * Deployment（replicas 3）を作ったときの、組み込みの観測する箇所で取れる処理の流れを短くしたもの。Pod の3つの作成は、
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

/**
 * Deployment（replicas 3）を作ってから、ReplicaSet と Deployment の状態を書き戻すまでの長いトレース。Pod ごとの
 * 「作成 → etcd → スケジュール → バインド → etcd」を、gap 個のイベントずつずらして入り混ぜる。gap がこの流れの長さ
 * （11）なら、Pod は1つずつ順に進む。
 */
function longDeployment(gap: number) {
  const steps: [string, string, string][] = [];
  const links: [string, string][] = [];
  const add = (component: string, probe: string, from?: string) => {
    const id = `s${steps.length + 1}`;
    steps.push([id, component, probe]);
    if (from !== undefined) {
      links.push([from, id]);
    }
    return id;
  };
  const write = (from: string) =>
    add("etcd", "etcd-watch-notify", add("etcd", "etcd-txn-recv", add(api, "apiserver-etcd-write", from)));
  const sync = (from: string, ...probes: string[]) => probes.reduce((prev, probe) => add(kcm, probe, prev), from);
  let k = sync(
    add(api, "apiserver-etcd-watch-recv", write(add(api, "apiserver-create"))),
    "kcm-deployment-add-event",
    "kcm-deployment-sync",
    "kcm-replicaset-created",
  );
  k = sync(add(api, "apiserver-etcd-watch-recv", write(k)), "kcm-replicaset-add-event", "kcm-replicaset-sync");
  const flow: [string, string][] = [
    [api, "apiserver-etcd-write"],
    ["etcd", "etcd-txn-recv"],
    ["etcd", "etcd-watch-notify"],
    [api, "apiserver-etcd-watch-recv"],
    [sched, "scheduler-queue-add"],
    [sched, "scheduler-schedule-one"],
    [sched, "scheduler-bind"],
    [api, "apiserver-etcd-write"],
    ["etcd", "etcd-txn-recv"],
    ["etcd", "etcd-watch-notify"],
    [api, "apiserver-etcd-watch-recv"],
  ];
  const order = [0, 1, 2]
    .flatMap((pod) => flow.map((_, at) => ({ pod, at, time: pod * gap + at })))
    .sort((x, y) => x.time - y.time || x.pod - y.pod);
  const last: string[] = [];
  for (const { pod, at } of order) {
    const [component, probe] = flow[at];
    last[pod] = add(component, probe, at === 0 ? add(kcm, "kcm-create-pods", k) : last[pod]);
  }
  k = sync(last[0], "kcm-pod-update-event", "kcm-replicaset-sync", "kcm-replicaset-status");
  k = sync(
    add(api, "apiserver-etcd-watch-recv", write(k)),
    "kcm-replicaset-update-event",
    "kcm-deployment-sync",
    "kcm-deployment-status",
  );
  write(k);
  return trace(steps, links);
}

/** longDeployment の、Pod のあとに ReplicaSet と Deployment の状態を書き戻す受け渡し。 */
const statusUpdates = [
  "kube-apiserver → kube-controller-manager",
  "kube-controller-manager → kube-apiserver",
  "kube-apiserver → etcd",
  "etcd → kube-apiserver",
  "kube-apiserver → kube-controller-manager",
  "kube-controller-manager → kube-apiserver",
  "kube-apiserver → etcd",
];

/**
 * kube-apiserver が受け取った1つの書き込みのあと、kube-apiserver と etcd の往復が times 回続いてから、
 * kube-controller-manager が気づくトレース。ステータスの書き戻しが続くときの形。
 */
function roundTrips(times: number) {
  const steps: [string, string, string][] = [];
  const links: [string, string][] = [];
  const add = (component: string, probe: string, from?: string) => {
    const id = `s${steps.length + 1}`;
    steps.push([id, component, probe]);
    if (from !== undefined) {
      links.push([from, id]);
    }
    return id;
  };
  let at = add(api, "apiserver-create");
  for (let i = 0; i < times; i++) {
    const notify = add("etcd", "etcd-watch-notify", add("etcd", "etcd-txn-recv", add(api, "apiserver-etcd-write", at)));
    at = add(api, "apiserver-etcd-watch-recv", notify);
  }
  add(kcm, "kcm-deployment-add-event", at);
  return trace(steps, links);
}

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

  it("merges only the Pod flows split from one sync, and keeps the later handoffs apart in a long trace", () => {
    // 同じ受け渡しが近くに出るたびにまとめると、まとめたものがほかの受け渡しを呑み込んでつながり、全体が2件になった（#748）。
    expect(draftSubgoals(longDeployment(1), describeStep).map((d) => [d.title, d.from, d.to])).toEqual([
      ["kube-apiserver", "s1", "s2"],
      ["kube-apiserver → etcd", "s3", "s4"],
      ["etcd → kube-apiserver", "s5", "s5"],
      ["kube-apiserver → kube-controller-manager", "s6", "s8"],
      ["kube-controller-manager → kube-apiserver", "s9", "s9"],
      ["kube-apiserver → etcd", "s10", "s11"],
      ["etcd → kube-apiserver", "s12", "s12"],
      ["kube-apiserver → kube-controller-manager", "s13", "s15"],
      // ReplicaSet の同期から作った3つの Pod の作成とスケジュール。
      ["kube-controller-manager → kube-apiserver → etcd → kube-scheduler", "s16", "s35"],
      // 3つの Pod のバインドの書き込み。
      ["kube-scheduler → kube-apiserver → etcd", "s36", "s50"],
      ...statusUpdates.map((title, i) => [
        title,
        ["s51", "s54", "s55", "s57", "s58", "s61", "s62"][i],
        ["s53", "s54", "s56", "s57", "s60", "s61", "s63"][i],
      ]),
    ]);
  });

  it.each([2, 3, 5, 11])("keeps the handoffs after the Pods apart when the Pod flows are %i events apart", (gap) => {
    const titles = draftSubgoals(longDeployment(gap), describeStep).map((d) => d.title);
    expect(titles.slice(-statusUpdates.length)).toEqual(statusUpdates);
    expect(titles.slice(0, 8)).toEqual([
      "kube-apiserver",
      "kube-apiserver → etcd",
      "etcd → kube-apiserver",
      "kube-apiserver → kube-controller-manager",
      "kube-controller-manager → kube-apiserver",
      "kube-apiserver → etcd",
      "etcd → kube-apiserver",
      "kube-apiserver → kube-controller-manager",
    ]);
  });

  it("keeps the writes apart when kube-apiserver received their requests during the same processing", () => {
    // r1 と r2 は、kube-controller-manager の処理のあいだに受け取った別々の要求。
    const t = trace(
      [
        ["a1", api, "apiserver-etcd-watch-recv"],
        ["k1", kcm, "kcm-deployment-add-event"],
        ["r1", api, "apiserver-request-body"],
        ["r2", api, "apiserver-request-body"],
        ["w1", api, "apiserver-etcd-write"],
        ["e1", "etcd", "etcd-mvcc-put"],
        ["a2", api, "apiserver-etcd-watch-recv"],
        ["s1", sched, "scheduler-queue-add"],
        ["w2", api, "apiserver-etcd-write"],
        ["e2", "etcd", "etcd-mvcc-put"],
      ],
      [
        ["a1", "k1"],
        ["r1", "w1"],
        ["w1", "e1"],
        ["e1", "a2"],
        ["a2", "s1"],
        ["r2", "w2"],
        ["w2", "e2"],
      ],
    );
    t.steps.filter((s) => s.probe === "apiserver-request-body").forEach((s) => (s.kind = "apiserver-request"));
    expect(draftSubgoals(t, describeStep).map((d) => d.title)).toEqual([
      "kube-apiserver",
      "kube-apiserver → kube-controller-manager",
      "kube-apiserver → etcd",
      "etcd → kube-apiserver",
      "kube-apiserver → kube-scheduler",
      "kube-apiserver → etcd",
    ]);
  });

  it("merges the round trips between kube-apiserver and etcd that come one after another", () => {
    // 1往復ずつの下書きが何十件も並ぶと、読む単位として多すぎる（#756）。
    expect(draftSubgoals(roundTrips(20), describeStep).map((d) => [d.title, d.from, d.to])).toEqual([
      ["kube-apiserver", "s1", "s2"],
      ["kube-apiserver ↔ etcd", "s3", "s81"],
      ["kube-apiserver → kube-controller-manager", "s82", "s82"],
    ]);
    // まとめた下書きの説明も、範囲の最初のステップの説明にする。
    expect(draftSubgoals(roundTrips(2), describeStep)[1]).toEqual({
      title: "kube-apiserver ↔ etcd",
      description: "etcd が Txn を受け取る。",
      from: "s3",
      to: "s9",
    });
  });

  it("keeps a single round trip between kube-apiserver and etcd apart", () => {
    expect(draftSubgoals(roundTrips(1), describeStep).map((d) => d.title)).toEqual([
      "kube-apiserver",
      "kube-apiserver → etcd",
      "etcd → kube-apiserver",
      "kube-apiserver → kube-controller-manager",
    ]);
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

describe("adjusting a range", () => {
  const drafts = draftSubgoals(deployment, describeStep);

  it("offers the related steps from the start of the previous draft to the end of the next one", () => {
    expect(rangeChoices(deployment, drafts, 1).map((c) => c.id)).toEqual(["a1", "e1", "e2", "e3", "a2"]);
    expect(rangeChoices(deployment, drafts, 0).map((c) => c.id)).toEqual(["a1", "e1", "e2", "e3"]);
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
