import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import {
  GoalBreakpointFailureSchema,
  GoalSchema,
  GoalStepRangeSchema,
  UnsavedProbesSchema,
  type Goal,
} from "../../gen/ui/v1/ui_pb";
import {
  addSubgoal,
  canSave,
  describeFailure,
  describeUnsavedProbes,
  editsOf,
  goalSubmitUrl,
  goalTraceRows,
  goalUrl,
  hasChanges,
  isValidTitle,
  parseGoalPanel,
  removeSubgoal,
  sameContent,
  subgoalProgress,
  updateSubgoal,
  withEdits,
} from "./goals";

type GoalInit = Exclude<MessageInitShape<typeof GoalSchema>, Goal>;

const goalInit: GoalInit = {
  id: "g1",
  title: "Pod を増やすのはだれか",
  object: "kind: Deployment",
  note: "メモ",
  traces: ["t1"],
  subgoals: [
    { id: "sg-a", title: "a", done: true, note: "a のメモ", steps: { trace: "t1", from: "s1", to: "s3" } },
    { id: "sg-b", title: "b", done: false },
  ],
};
const goal = create(GoalSchema, goalInit);

describe("goals", () => {
  it("escapes the goal ID in the URL", () => {
    expect(goalUrl("a/b")).toBe("/goals/a%2Fb");
  });

  it.each([
    ["Pod を増やす", true],
    ["  ", false],
    ["", false],
  ])("accepts %j as a title: %s", (title, want) => {
    expect(isValidTitle(title)).toBe(want);
  });

  it("counts the finished subgoals", () => {
    expect(subgoalProgress(goal)).toBe("サブゴール 1/2 済み");
    expect(subgoalProgress(create(GoalSchema, { title: "x" }))).toBe("");
  });

  it("compares only what saving a goal writes", () => {
    const kept: GoalInit = {
      revision: "r2",
      traces: ["t1", "t2"],
      snapshots: ["s1"],
      breakpoints: [{ component: "etcd" }],
      updatedAt: { seconds: 9n },
    };
    expect(sameContent(goal, create(GoalSchema, { ...goalInit, ...kept }))).toBe(true);
    const written: GoalInit[] = [
      { title: "x" },
      { object: "" },
      { note: "" },
      { conclusion: "x" },
      { closed: true },
      { subgoals: [] },
      { stepNotes: [{ trace: "t1", step: "s1", note: "x" }] },
    ];
    for (const change of written) {
      expect(sameContent(goal, create(GoalSchema, { ...goalInit, ...change })), JSON.stringify(change)).toBe(false);
    }
  });

  it("ignores the ID that saving gave to a new subgoal, but not another one", () => {
    const added = withEdits(goal, { ...editsOf(goal), subgoals: addSubgoal(editsOf(goal).subgoals) });
    expect(added.subgoals.map((s) => s.id)).toEqual(["sg-a", "sg-b", ""]);
    const saved = create(GoalSchema, {
      ...goalInit,
      subgoals: added.subgoals.map((s) => ({ ...s, id: s.id || "sg-new" })),
    });
    expect(sameContent(added, saved)).toBe(true);
    expect(sameContent(saved, added)).toBe(false);
  });

  it("replaces only the edited fields and trims the title", () => {
    const edited = withEdits(goal, { ...editsOf(goal), title: "  新しい文 ", object: "", note: "書いた" });
    expect(edited).toMatchObject({ id: "g1", title: "新しい文", object: "", note: "書いた", traces: ["t1"] });
    expect(goal.title).toBe("Pod を増やすのはだれか");
  });

  it("finds changes ignoring spaces around the title", () => {
    expect(hasChanges(goal, { ...editsOf(goal), title: ` ${goal.title} ` })).toBe(false);
    expect(hasChanges(goal, { ...editsOf(goal), note: "別" })).toBe(true);
  });

  it("adds, renames, finishes and removes subgoals, keeping their notes, and trims their titles when saving", () => {
    const start = editsOf(goal);
    expect(start.subgoals).toEqual([
      { id: "sg-a", title: "a", done: true, note: "a のメモ", steps: goal.subgoals[0].steps },
      { id: "sg-b", title: "b", done: false, note: "" },
    ]);
    const added = addSubgoal(start.subgoals);
    expect(added.at(-1)).toEqual({ title: "", done: false, note: "" });
    // 空の文のサブゴールがあるあいだは保存できない。
    expect(canSave({ ...start, subgoals: added })).toBe(false);
    const named = updateSubgoal(added, 2, { title: " c " });
    const finished = updateSubgoal(named, 1, { done: true });
    const removed = removeSubgoal(finished, 0);
    const edits = { ...start, subgoals: removed };
    expect(canSave(edits)).toBe(true);
    expect(hasChanges(goal, edits)).toBe(true);
    expect(withEdits(goal, edits).subgoals.map((s) => ({ title: s.title, done: s.done, note: s.note }))).toEqual([
      { title: "b", done: true, note: "" },
      { title: "c", done: false, note: "" },
    ]);
    // 元の並びは変えない。
    expect(start.subgoals).toHaveLength(2);
  });

  it("keeps the steps of a subgoal drafted from a trace, and finds a change of them", () => {
    const start = editsOf(goal);
    expect(withEdits(goal, start).subgoals[0].steps).toMatchObject({ trace: "t1", from: "s1", to: "s3" });
    const moved = updateSubgoal(start.subgoals, 0, {
      steps: create(GoalStepRangeSchema, { trace: "t1", from: "s2", to: "s3" }),
    });
    expect(hasChanges(goal, { ...start, subgoals: moved })).toBe(true);
  });

  it("finds no subgoal change when only the spaces around a subgoal title differ", () => {
    const start = editsOf(goal);
    expect(hasChanges(goal, { ...start, subgoals: updateSubgoal(start.subgoals, 0, { title: " a " }) })).toBe(false);
  });

  it("describes a breakpoint that could not be placed", () => {
    const f = create(GoalBreakpointFailureSchema, {
      breakpoint: { component: "kube-apiserver", location: { file: "main.go", line: 10n } },
      message: "動いていません",
    });
    expect(describeFailure({ ...f, reason: "line-not-in-binary" })).toMatch(
      /^kube-apiserver の main.go:10: この行に当たるコードが、動いているバイナリにありません/,
    );
    expect(describeFailure(f)).toBe("kube-apiserver の main.go:10: 原因は「元のエラーを見る」で確かめてください");
    expect(describeFailure(create(GoalBreakpointFailureSchema, { message: "attach failed" }))).toBe(
      "原因は「元のエラーを見る」で確かめてください",
    );
  });
});

describe("parseGoalPanel", () => {
  it.each([
    ["breakpoints", "breakpoints"],
    ["snapshots", "snapshots"],
    ["variables", "breakpoints"],
    [null, "breakpoints"],
  ] as const)("reads %s as %s", (value, want) => {
    expect(parseGoalPanel(value)).toBe(want);
  });
});

describe("goalSubmitUrl", () => {
  it("opens the submit page with the goal, escaping the ID", () => {
    expect(goalSubmitUrl("g1")).toBe("/submit?goal=g1");
    expect(goalSubmitUrl("a&b")).toBe("/submit?goal=a%26b");
  });
});

describe("goalTraceRows", () => {
  it("keeps the order of the goal, pairs each trace with its summary, and keeps one row per ID", () => {
    const rows = goalTraceRows(["t2", "gone", "t1", "t2"], [{ id: "t1" }, { id: "t2" }, { id: "t3" }]);
    expect(rows).toEqual([
      { id: "t2", summary: { id: "t2" } },
      { id: "gone", summary: undefined },
      { id: "t1", summary: { id: "t1" } },
    ]);
  });
});

describe("describeUnsavedProbes", () => {
  it("lists the added probes with their point, then the removed ones", () => {
    const u = create(UnsavedProbesSchema, {
      added: [
        { id: "a", component: "kube-scheduler", function: "k8s.io/kubernetes/pkg/scheduler.(*Scheduler).scheduleOne" },
        { id: "b", component: "etcd", function: "x.f", file: "a.go", line: 3n },
      ],
      removed: [{ component: "kube-scheduler", id: "c" }],
    });
    expect(describeUnsavedProbes(u)).toEqual([
      "足した kube-scheduler の a（scheduler.(*Scheduler).scheduleOne の入口）",
      "足した etcd の b（x.f、a.go の 3 行目）",
      "外した kube-scheduler の c",
    ]);
  });
});
