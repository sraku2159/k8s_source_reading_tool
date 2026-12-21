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
