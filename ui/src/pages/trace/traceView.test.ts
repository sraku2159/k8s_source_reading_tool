import { create } from "@bufbuild/protobuf";
import { TimestampSchema } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError } from "@connectrpc/connect";
import { describe, expect, it } from "vitest";
import { AccessSchema, FlowFactsSchema, LossSchema, StepSchema } from "../../gen/trace/v1/trace_pb";
import { TraceSchema } from "../../gen/ui/v1/ui_pb";
import {
  buildTraceView,
  describeAccessSource,
  describeAccessTarget,
  describeFlowHook,
  describeLoss,
  describeStep,
  describeTraceError,
  formatKey,
  formatNumbers,
  hasLaterTimeFirst,
  hasNumbersOutOfOrder,
  describeRestartReason,
  isLeftOut,
  groupLosses,
  interleaveMarks,
  interleaveSnapshots,
  mergeMarks,
  positionAmong,
  type MarkLine,
  type StepRow,
} from "./traceView";

const steps = [
  { id: "s1", component: "kube-apiserver", function: "create" },
  { id: "s2", component: "kube-controller-manager", probe: "workqueue-add" },
  { id: "s3", component: "kube-controller-manager", probe: "workqueue-add" },
  { id: "s4", component: "kube-controller-manager", probe: "sync" },
  { id: "s5", component: "kube-controller-manager", probe: "sync" },
  { id: "s6", component: "kube-scheduler", function: "schedule" },
  { id: "s7", component: "etcd", function: "put" },
];

const finished = create(TraceSchema, {
  id: "t",
  steps,
  result: {
    merges: [{ steps: ["s2", "s3"], key: { kind: "workqueue-key", value: "default/web" } }],
    uncorrelated: ["s6", "s7", "unknown"],
  },
  repetitions: [
    { component: "kube-controller-manager", probe: "workqueue-add", steps: ["s2", "s3"] },
    { component: "kube-controller-manager", probe: "sync", steps: ["s4", "s5"] },
  ],
});

describe("buildTraceView", () => {
  it("hides the unrelated accesses by default and shows them marked when asked", () => {
    const trace = create(TraceSchema, {
      steps: [{ id: "s1" }, { id: "s2" }],
      accesses: [{ id: "n1" }, { id: "n2" }],
      result: { unrelated: ["s2", "n2"] },
    });
    const hidden = buildTraceView(trace);
    expect(hidden.accesses.map((a) => [a.access.id, a.unrelated ?? false])).toEqual([["n1", false]]);
    expect(hidden.unrelatedCount).toBe(2);
    const shown = buildTraceView(trace, { showUnrelated: true });
    expect(shown.accesses.map((a) => [a.access.id, a.unrelated ?? false])).toEqual([
      ["n1", false],
      ["n2", true],
    ]);
  });

  it("lists the correlated steps in the order of the trace", () => {
    const view = buildTraceView(finished);
    expect(view.recording).toBe(false);
    expect(view.rows.map((r) => r.step.id)).toEqual(["s1", "s2", "s3", "s4", "s5"]);
  });

  it("marks the steps merged into one processing and summarizes each group", () => {
    const view = buildTraceView(finished);
    expect(view.rows.map((r) => r.merge)).toEqual([
      undefined,
      { group: 1, size: 2 },
      { group: 1, size: 2 },
      undefined,
      undefined,
    ]);
    expect(view.merges.map((m) => [m.group, formatKey(m.key), formatNumbers(m.rows)])).toEqual([
      [1, "workqueue-key=default/web", "2、3"],
    ]);
  });

  it("marks the repeated steps with which time they are", () => {
    const view = buildTraceView(finished);
    expect(view.rows.find((r) => r.step.id === "s5")?.repetition).toEqual({ nth: 2, count: 2 });
    expect(view.repetitions.map((r) => [r.probe, r.rows.length])).toEqual([
      ["workqueue-add", 2],
      ["sync", 2],
    ]);
  });

  it("puts the uncorrelated steps last and skips unknown IDs", () => {
    const view = buildTraceView(finished);
    expect(view.unmatched.map((r) => r.step.id)).toEqual(["s6", "s7"]);
  });

  it("hides the unrelated steps by default, with the merge groups holding them, and recounts the repetitions", () => {
    const trace = create(TraceSchema, {
      id: "t",
      steps,
      result: {
        merges: [{ steps: ["s2", "s3"] }, { steps: ["s4", "s5"] }],
        uncorrelated: ["s6", "s7"],
        unrelated: ["s3", "s5", "unknown"],
      },
      repetitions: [
        { component: "kube-controller-manager", probe: "workqueue-add", steps: ["s2", "s3"] },
        { component: "kube-controller-manager", probe: "sync", steps: ["s4", "s5"] },
      ],
    });
    const hidden = buildTraceView(trace);
    expect(hidden.unrelatedCount).toBe(2);
    expect(hidden.rows.map((r) => [r.step.id, r.merge, r.repetition, r.unrelated])).toEqual([
      ["s1", undefined, undefined, undefined],
      ["s2", undefined, undefined, undefined],
      ["s4", undefined, undefined, undefined],
    ]);
    expect(hidden.merges).toEqual([]);
    expect(hidden.repetitions).toEqual([]);
    expect(hidden.unmatched.map((r) => r.step.id)).toEqual(["s6", "s7"]);

    const shown = buildTraceView(trace, { showUnrelated: true });
    expect(shown.unrelatedCount).toBe(2);
    expect(shown.rows.map((r) => [r.step.id, r.merge?.group, r.repetition?.count, r.unrelated])).toEqual([
      ["s1", undefined, undefined, undefined],
      ["s2", 1, 2, undefined],
      ["s3", 1, 2, true],
      ["s4", 2, 2, undefined],
      ["s5", 2, 2, true],
    ]);
    expect(shown.merges.map((m) => m.group)).toEqual([1, 2]);
  });

  it("keeps the group numbers of the merge groups left when hiding the unrelated steps", () => {
    const trace = create(TraceSchema, {
      id: "t",
      steps,
      result: { merges: [{ steps: ["s2", "s3"] }, { steps: ["s4", "s5"] }], unrelated: ["s3"] },
    });
    const view = buildTraceView(trace);
    expect(view.merges.map((m) => [m.group, m.rows.map((r) => r.step.id)])).toEqual([[2, ["s4", "s5"]]]);
    expect(view.rows.find((r) => r.step.id === "s4")?.merge).toEqual({ group: 2, size: 2 });
  });

  it("is recording and shows every step while the trace has no result", () => {
    const view = buildTraceView(create(TraceSchema, { id: "t", steps: steps.slice(0, 2) }));
    expect(view.recording).toBe(true);
    expect(view.rows.map((r) => r.step.id)).toEqual(["s1", "s2"]);
    expect(view.merges).toEqual([]);
    expect(view.unmatched).toEqual([]);
  });
});

describe("describeStep", () => {
  it("shows the function, else the probe", () => {
    expect(describeStep(create(StepSchema, { function: "f", probe: "p" }))).toBe("f");
    expect(describeStep(create(StepSchema, { probe: "p" }))).toBe("p");
  });
});

describe("describeLoss", () => {
  it("shows the count of dropped events", () => {
    expect(describeLoss(create(LossSchema, { id: "l1", count: 4n }))).toBe("取りこぼしたイベント 4 件以上");
  });
});

describe("formatting", () => {
  it("says when the trace is not found", () => {
    expect(describeTraceError("取得", new ConnectError("t1", Code.NotFound))).toEqual({
      text: "取得に失敗しました。トレースが見つかりません。すでに消えているかもしれません。",
      detail: "[not_found] t1",
    });
    expect(describeTraceError("取得", new ConnectError("boom", Code.Internal))).toEqual({
      text: "取得に失敗しました。原因は「元のエラーを見る」で確かめてください。",
      detail: "[internal] boom",
    });
  });
});

describe("interleaveSnapshots", () => {
  const row = (id: string, seconds?: bigint): StepRow => ({
    step: create(StepSchema, { id, ...(seconds === undefined ? {} : { time: { seconds } }) }),
  });
  const at = (seconds: bigint, nanos = 0) => create(TimestampSchema, { seconds, nanos });
  const labels = (lines: ReturnType<typeof interleaveSnapshots>) =>
    lines.map((l) => (l.kind === "step" ? l.row.step.id : `[${l.mark.id}]`));

  it("puts each mark before the first step taken after it, keeping the order of the marks", () => {
    const rows = [row("s1", 10n), row("s2", 20n), row("s3", 30n)];
    const marks = [
      { id: "a", takenAt: at(15n) },
      { id: "b", takenAt: at(15n, 1) },
      { id: "c", takenAt: at(30n) },
    ];
    expect(labels(interleaveSnapshots(rows, marks))).toEqual(["s1", "[a]", "[b]", "s2", "s3", "[c]"]);
  });

  it("puts a mark before every step when it was taken first, and treats steps without a time as earlier", () => {
    const rows = [row("s1"), row("s2", 20n)];
    expect(labels(interleaveSnapshots(rows, [{ id: "a", takenAt: at(5n) }]))).toEqual(["s1", "[a]", "s2"]);
  });

  it("puts marks without a time, and marks with no step at all, at the end", () => {
    expect(labels(interleaveSnapshots([row("s1", 10n)], [{ id: "a" }]))).toEqual(["s1", "[a]"]);
    expect(labels(interleaveSnapshots([], [{ id: "a", takenAt: at(1n) }]))).toEqual(["[a]"]);
  });
});

describe("mergeMarks and interleaveMarks", () => {
  const at = (seconds: bigint) => create(TimestampSchema, { seconds });
  const row = (id: string, seconds: bigint): StepRow => ({
    step: create(StepSchema, { id, time: { seconds } }),
  });
  const markLabel = (l: MarkLine): string => {
    switch (l.kind) {
      case "snapshot":
        return `[${l.mark.id}]`;
      case "restart":
        return `<${l.mark.component}>`;
      case "access":
        return `(${l.access.id})`;
      case "loss":
        return `!${l.loss.id}`;
    }
  };
  const label = (l: ReturnType<typeof interleaveMarks>[number]) => (l.kind === "step" ? l.row.step.id : markLabel(l));
  const access = (id: string, seconds?: bigint) => ({ access: accessMessage(id, seconds) });
  const accessMessage = (id: string, seconds?: bigint) =>
    create(AccessSchema, { id, time: seconds === undefined ? undefined : at(seconds) });

  it("orders snapshots and restarts by time, snapshots first on a tie, and those without a time last", () => {
    const merged = mergeMarks(
      [{ id: "a", takenAt: at(20n) }, { id: "b" }],
      [
        { component: "x", at: at(20n), reason: "" },
        { component: "y", at: at(10n), reason: "" },
        { component: "z", reason: "" },
      ],
    );
    expect(merged.map(markLabel)).toEqual(["<y>", "[a]", "<x>", "[b]", "<z>"]);
  });

  it("puts restarts between the steps like snapshots", () => {
    const lines = interleaveMarks(
      [row("s1", 10n), row("s2", 30n)],
      mergeMarks([{ id: "a", takenAt: at(20n) }], [{ component: "x", at: at(25n), reason: "leader-lost" }]),
    );
    expect(lines.map(label)).toEqual(["s1", "[a]", "<x>", "s2"]);
  });

  it("orders accesses with the marks by time, after snapshots and restarts on a tie", () => {
    const merged = mergeMarks(
      [{ id: "a", takenAt: at(20n) }],
      [{ component: "x", at: at(20n), reason: "" }],
      [access("n1", 20n), access("n2", 5n), access("n3")],
    );
    expect(merged.map(markLabel)).toEqual(["(n2)", "[a]", "<x>", "(n1)", "(n3)"]);
  });

  it("puts accesses between the steps at their times", () => {
    const lines = interleaveMarks(
      [row("s1", 10n), row("s2", 30n)],
      mergeMarks([], [], [access("n1", 10n), access("n2", 31n)]),
    );
    expect(lines.map(label)).toEqual(["s1", "(n1)", "s2", "(n2)"]);
  });

  it("orders the lost events with the marks by time, last on a tie, and puts them between the steps", () => {
    const loss = (id: string, seconds?: bigint) =>
      create(LossSchema, { id, count: 1n, time: seconds === undefined ? undefined : at(seconds) });
    const merged = mergeMarks(
      [{ id: "a", takenAt: at(20n) }],
      [],
      [access("n1", 20n)],
      [loss("l1", 20n), loss("l2", 5n), loss("l3")],
    );
    expect(merged.map(markLabel)).toEqual(["!l2", "[a]", "(n1)", "!l1", "!l3"]);
    const lines = interleaveMarks([row("s1", 10n), row("s2", 30n)], mergeMarks([], [], [], [loss("l1", 11n)]));
    expect(lines.map(label)).toEqual(["s1", "!l1", "s2"]);
  });

  it("puts the losses of a component in one line until the component is observed again", () => {
    const loss = (id: string, component: string, count: bigint, seconds: bigint) =>
      create(LossSchema, { id, component, count, time: at(seconds) });
    const step = (id: string, component: string, seconds: bigint): StepRow => ({
      step: create(StepSchema, { id, component, time: { seconds } }),
    });
    const lines = interleaveMarks(
      [step("s1", "api", 10n), step("s2", "etcd", 13n), step("s3", "api", 20n)],
      mergeMarks(
        [{ id: "a", takenAt: at(14n) }],
        [{ component: "etcd", at: at(16n), reason: "" }],
        [],
        [
          loss("l1", "api", 2n, 11n),
          loss("l2", "etcd", 5n, 12n),
          loss("l3", "api", 3n, 12n),
          loss("l4", "api", 4n, 15n),
          loss("l5", "etcd", 1n, 15n),
          loss("l6", "etcd", 1n, 17n),
          loss("l7", "api", 1n, 21n),
        ],
      ),
    );
    const grouped = groupLosses(lines);
    expect(grouped.map((l) => (l.kind === "loss" ? [l.loss.id, l.loss.count, l.until?.seconds] : label(l)))).toEqual([
      "s1",
      ["l1", 9n, 15n],
      ["l2", 5n, undefined],
      "s2",
      "[a]",
      ["l5", 1n, undefined],
      "<etcd>",
      ["l6", 1n, undefined],
      "s3",
      ["l7", 1n, undefined],
    ]);
  });

  it("describes only the known reason", () => {
    expect(describeRestartReason("leader-lost")).toBe("リースを更新できず、リーダーを失って終わったため");
    expect(describeRestartReason("")).toBe("");
    expect(describeRestartReason("something-new")).toBe("");
    expect(["unrecorded", "leader-lost", "", "something-new"].map((reason) => isLeftOut({ reason }))).toEqual([
      true,
      false,
      false,
      false,
    ]);
  });
});

describe("describeAccessTarget and describeAccessSource", () => {
  const flow = (ip: string) =>
    create(FlowFactsSchema, {
      protocol: "tcp",
      hook: "local-out",
      original: {
        srcIp: ip === "v6" ? "fd00::5" : "10.244.0.5",
        srcPort: 40000,
        dstIp: ip === "v6" ? "fd00:96::1" : "10.96.0.100",
        dstPort: 80,
      },
      reply: { srcIp: ip === "v6" ? "fd00::9" : "10.244.0.9", srcPort: 8080, dstIp: "10.244.0.5", dstPort: 40000 },
    });

  it("joins the original destination and the rewritten one", () => {
    const a = create(AccessSchema, { id: "n1", flow: flow("v4") });
    expect(describeAccessTarget(a)).toBe("tcp 10.96.0.100:80 → 10.244.0.9:8080");
    expect(describeAccessSource(a)).toBe("10.244.0.5:40000");
  });

  it("puts IPv6 addresses in brackets", () => {
    const a = create(AccessSchema, { id: "n1", flow: flow("v6") });
    expect(describeAccessTarget(a)).toBe("tcp [fd00:96::1]:80 → [fd00::9]:8080");
    expect(describeAccessSource(a)).toBe("[fd00::5]:40000");
  });

  it("shows nothing without the tuples", () => {
    const a = create(AccessSchema, { id: "n1" });
    expect(describeAccessTarget(a)).toBe("");
    expect(describeAccessSource(a)).toBe("");
  });

  it("describes only the known hooks", () => {
    expect(describeFlowHook("prerouting")).toBe("Node に入ってきた接続（Node の上の Pod か、Node の外から）");
    expect(describeFlowHook("local-out")).toBe("Node の中のプロセスから出た接続");
    expect(describeFlowHook("")).toBe("");
  });
});

describe("the order of the times", () => {
  const time = (ms: number) => create(TimestampSchema, { seconds: 1n, nanos: ms * 1_000_000 });
  const at = (ms: number | undefined) => (ms === undefined ? {} : { time: time(ms) });
  // 戻りで観測した etcd への書き込み（6）を、そこから始まった処理より先に並べた形。
  const flow = [6, 1, 2, undefined, 4];

  it.each([
    [0, 0],
    [1, 2],
    [3, 4],
    [5, 5],
    [6, 5],
    [undefined, 5],
  ])("puts a mark at %s after the last step before it", (ms, want) => {
    expect(positionAmong(flow.map(at), ms === undefined ? undefined : time(ms))).toBe(want);
  });

  it("finds a row put before the rows of an earlier time", () => {
    const rows = (times: (number | undefined)[]) =>
      times.map((ms, i): StepRow => ({ step: create(StepSchema, { id: `s${i}`, ...at(ms) }) }));
    expect(hasLaterTimeFirst(rows(flow))).toBe(true);
    expect(hasLaterTimeFirst(rows([3, undefined, 1]))).toBe(true);
    expect(hasLaterTimeFirst(rows([1, undefined, 1, 4]))).toBe(false);
    expect(hasLaterTimeFirst([])).toBe(false);
  });

  it("finds a row numbered before the row above it", () => {
    const rows = (ids: string[]) => ids.map((id): StepRow => ({ step: create(StepSchema, { id }) }));
    expect(hasNumbersOutOfOrder(rows(["s1", "s3", "s2"]))).toBe(true);
    expect(hasNumbersOutOfOrder(rows(["s1", "s3", "s7"]))).toBe(false);
    expect(hasNumbersOutOfOrder(rows(["b", "a"]))).toBe(false);
  });
});
