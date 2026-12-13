import { create } from "@bufbuild/protobuf";
import { TimestampSchema, timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError } from "@connectrpc/connect";
import { describe, expect, it } from "vitest";
import { StepSchema } from "../../gen/trace/v1/trace_pb";
import { TraceSchema } from "../../gen/ui/v1/ui_pb";
import {
  buildTraceView,
  describeStep,
  describeTraceError,
  formatClock,
  formatDateTime,
  formatKey,
  describeRestartReason,
  interleaveMarks,
  interleaveSnapshots,
  mergeMarks,
  type StepRow,
} from "./traceView";

const steps = [
  { id: "s1", component: "kube-apiserver", function: "create" },
  { id: "s2", component: "kube-controller-manager", probe: "workqueue-add" },
  { id: "s3", component: "kube-controller-manager", probe: "workqueue-add" },
  { id: "s4", component: "kube-controller-manager", probe: "sync" },
  { id: "s5", component: "kube-controller-manager", probe: "sync" },
  { id: "s6", component: "kube-scheduler", function: "schedule" },
  { id: "lost", component: "etcd", lost: 4n },
];

const finished = create(TraceSchema, {
  id: "t",
  steps,
  result: {
    merges: [{ steps: ["s2", "s3"], key: { kind: "workqueue-key", value: "default/web" } }],
    uncorrelated: ["s6", "lost", "unknown"],
  },
  repetitions: [
    { component: "kube-controller-manager", probe: "workqueue-add", steps: ["s2", "s3"] },
    { component: "kube-controller-manager", probe: "sync", steps: ["s4", "s5"] },
  ],
});

describe("buildTraceView", () => {
  it("lists the correlated steps in the recorded order, keeping their numbers", () => {
    const view = buildTraceView(finished);
    expect(view.recording).toBe(false);
    expect(view.rows.map((r) => [r.order, r.step.id])).toEqual([
      [1, "s1"],
      [2, "s2"],
      [3, "s3"],
      [4, "s4"],
      [5, "s5"],
    ]);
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
    expect(view.merges.map((m) => [m.group, formatKey(m.key), m.rows.map((r) => r.order)])).toEqual([
      [1, "workqueue-key=default/web", [2, 3]],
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
    expect(view.unmatched.map((r) => [r.order, r.step.id])).toEqual([
      [6, "s6"],
      [7, "lost"],
    ]);
  });

  it("hides the unrelated steps by default, with the merge groups holding them, and recounts the repetitions", () => {
    const trace = create(TraceSchema, {
      id: "t",
      steps,
      result: {
        merges: [{ steps: ["s2", "s3"] }, { steps: ["s4", "s5"] }],
        uncorrelated: ["s6", "lost"],
        unrelated: ["s3", "s5", "unknown"],
      },
      repetitions: [
        { component: "kube-controller-manager", probe: "workqueue-add", steps: ["s2", "s3"] },
        { component: "kube-controller-manager", probe: "sync", steps: ["s4", "s5"] },
      ],
    });
    const hidden = buildTraceView(trace);
    expect(hidden.unrelatedCount).toBe(2);
    expect(hidden.rows.map((r) => [r.order, r.step.id, r.merge, r.repetition, r.unrelated])).toEqual([
      [1, "s1", undefined, undefined, undefined],
      [2, "s2", undefined, undefined, undefined],
      [4, "s4", undefined, undefined, undefined],
    ]);
    expect(hidden.merges).toEqual([]);
    expect(hidden.repetitions).toEqual([]);
    expect(hidden.unmatched.map((r) => r.step.id)).toEqual(["s6", "lost"]);

    const shown = buildTraceView(trace, { showUnrelated: true });
    expect(shown.unrelatedCount).toBe(2);
    expect(shown.rows.map((r) => [r.order, r.step.id, r.merge?.group, r.repetition?.count, r.unrelated])).toEqual([
      [1, "s1", undefined, undefined, undefined],
      [2, "s2", 1, 2, undefined],
      [3, "s3", 1, 2, true],
      [4, "s4", 2, 2, undefined],
      [5, "s5", 2, 2, true],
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
  it("shows the function, else the probe, and the count of dropped events", () => {
    expect(describeStep(create(StepSchema, { function: "f", probe: "p" }))).toBe("f");
    expect(describeStep(create(StepSchema, { probe: "p" }))).toBe("p");
    expect(describeStep(create(StepSchema, { lost: 4n }))).toBe("取りこぼしたイベント 4 件");
  });
});

describe("formatting", () => {
  it("formats times in the local time zone", () => {
    const t = timestampFromDate(new Date(2026, 11, 3, 4, 5, 6, 7));
    expect(formatClock(t)).toBe("04:05:06.007");
    expect(formatDateTime(t)).toBe("2026-12-03 04:05:06");
    expect(formatClock(undefined)).toBe("");
  });

  it("says when the trace is not found", () => {
    expect(describeTraceError("取得", new ConnectError("t1", Code.NotFound))).toBe(
      "取得に失敗しました。トレースが見つかりません（not_found）: t1",
    );
    expect(describeTraceError("取得", new ConnectError("boom", Code.Internal))).toBe(
      "取得に失敗しました（internal）: boom",
    );
  });
});

describe("interleaveSnapshots", () => {
  const row = (id: string, seconds?: bigint): StepRow => ({
    step: create(StepSchema, { id, ...(seconds === undefined ? {} : { time: { seconds } }) }),
    order: 0,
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
    order: 0,
  });
  const label = (l: ReturnType<typeof interleaveMarks>[number]) =>
    l.kind === "step" ? l.row.step.id : l.kind === "snapshot" ? `[${l.mark.id}]` : `<${l.mark.component}>`;

  it("orders snapshots and restarts by time, snapshots first on a tie, and those without a time last", () => {
    const merged = mergeMarks(
      [{ id: "a", takenAt: at(20n) }, { id: "b" }],
      [
        { component: "x", at: at(20n), reason: "" },
        { component: "y", at: at(10n), reason: "" },
        { component: "z", reason: "" },
      ],
    );
    expect(merged.map((l) => (l.kind === "snapshot" ? `[${l.mark.id}]` : `<${l.mark.component}>`))).toEqual([
      "<y>",
      "[a]",
      "<x>",
      "[b]",
      "<z>",
    ]);
  });

  it("puts restarts between the steps like snapshots", () => {
    const lines = interleaveMarks(
      [row("s1", 10n), row("s2", 30n)],
      mergeMarks([{ id: "a", takenAt: at(20n) }], [{ component: "x", at: at(25n), reason: "leader-lost" }]),
    );
    expect(lines.map(label)).toEqual(["s1", "[a]", "<x>", "s2"]);
  });

  it("describes only the known reason", () => {
    expect(describeRestartReason("leader-lost")).toBe("止めているあいだにリーダーを失って終わったため");
    expect(describeRestartReason("")).toBe("");
    expect(describeRestartReason("something-new")).toBe("");
  });
});
