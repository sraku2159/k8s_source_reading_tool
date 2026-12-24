import { create } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import { GoalSchema, TraceSchema } from "../../gen/ui/v1/ui_pb";
import { currentSubgoal, goalOfTrace, readPageGoal } from "./readGoal";

const trace = create(TraceSchema, { id: "t1", steps: [{ id: "s1" }, { id: "s2" }, { id: "s3" }, { id: "s4" }] });

const goal = create(GoalSchema, {
  id: "g1",
  title: "ゴール",
  traces: ["t1"],
  subgoals: [
    { title: "外側", steps: { trace: "t1", from: "s1", to: "s4" } },
    { title: "内側", steps: { trace: "t1", from: "s2", to: "s3" } },
    { title: "別のトレース", steps: { trace: "t2", from: "s1", to: "s4" } },
    { title: "消えたステップ", steps: { trace: "t1", from: "gone", to: "s4" } },
  ],
});

describe("currentSubgoal", () => {
  it("picks the innermost subgoal whose steps hold the step", () => {
    expect(currentSubgoal(goal, trace, "s3")?.title).toBe("内側");
    expect(currentSubgoal(goal, trace, "s4")?.title).toBe("外側");
  });

  // #1014: 並べ方を変える前に保存した区間は、両端（s13〜s18）だけを持つ。
  it("keeps the steps of the subgoals saved before the steps were put in the order of the flow", () => {
    const flow = create(TraceSchema, {
      id: "t1",
      steps: ["s12", "s14", "s25", "s15", "s18", "s13", "s47", "s19"].map((id) => ({ id })),
    });
    const saved = create(GoalSchema, {
      subgoals: [
        { title: "受け取る", steps: { trace: "t1", from: "s12", to: "s12" } },
        { title: "保存する", steps: { trace: "t1", from: "s13", to: "s18" } },
        { title: "同期する", steps: { trace: "t1", from: "s19", to: "s47" } },
      ],
    });
    const titles = flow.steps.map((s) => [s.id, currentSubgoal(saved, flow, s.id)?.title]);
    expect(titles).toEqual([
      ["s12", "受け取る"],
      ["s14", "保存する"],
      ["s25", "同期する"],
      ["s15", "保存する"],
      ["s18", "保存する"],
      ["s13", "保存する"],
      ["s47", "同期する"],
      ["s19", "同期する"],
    ]);
  });

  it("falls back to the first subgoal not done yet", () => {
    const g = create(GoalSchema, { subgoals: [{ title: "a", done: true }, { title: "b" }] });
    expect(currentSubgoal(g, trace, "s1")?.title).toBe("b");
    expect(currentSubgoal(create(GoalSchema, {}), trace, "s1")).toBeUndefined();
  });
});

describe("goalOfTrace", () => {
  it("prefers an open goal that holds the trace", () => {
    const closed = create(GoalSchema, { id: "c", traces: ["t1"], closed: true });
    expect(goalOfTrace([closed, goal], "t1")?.id).toBe("g1");
    expect(goalOfTrace([closed], "t1")?.id).toBe("c");
    expect(goalOfTrace([goal], "t9")).toBeUndefined();
  });

  it("makes the goal for the goal bar", () => {
    expect(readPageGoal([goal], trace, "s2")).toEqual({ goalId: "g1", title: "ゴール", subgoal: "内側" });
    expect(readPageGoal([], trace, "s2")).toBeUndefined();
  });
});
