import { describe, expect, it } from "vitest";
import { doneStages, goalStage, nextToRead } from "./goalStage";
import type { SubgoalEdit } from "./goals";

const subgoal = (done: boolean, steps?: SubgoalEdit["steps"]): SubgoalEdit => ({ title: "a", done, note: "", steps });

describe("goalStage", () => {
  const stage = (traces: string[], subgoals: SubgoalEdit[], { closed = false, recording = false } = {}) =>
    goalStage({ traces }, { subgoals, closed }, recording);

  it.each([
    ["トレースがなければ、記録する", stage([], []), "record"],
    ["トレースがなければ、サブゴールが済んでいても記録する", stage([], [subgoal(true)]), "record"],
    ["ゴールのトレースを記録の途中なら、まだ記録する", stage(["t1"], [], { recording: true }), "record"],
    ["サブゴールがなければ、分けて読む", stage(["t1"], []), "read"],
    ["済んでいないサブゴールがあれば、読む", stage(["t1"], [subgoal(true), subgoal(false)]), "read"],
    ["サブゴールがすべて済めば、結論を書く", stage(["t1"], [subgoal(true)]), "conclude"],
    ["閉じていれば、ほかによらず閉じた", stage([], [], { closed: true }), "closed"],
  ])("%s", (_, got, want) => {
    expect(got).toBe(want);
  });
});

describe("doneStages", () => {
  it("leaves out what was not done before the goal was closed", () => {
    expect(doneStages({ traces: [] }, { subgoals: [], conclusion: " " })).toEqual([]);
    expect(
      doneStages({ traces: ["t1"] }, { subgoals: [subgoal(true), subgoal(false)], conclusion: "分かった" }),
    ).toEqual(["record", "conclude"]);
    expect(doneStages({ traces: ["t1"] }, { subgoals: [subgoal(true)], conclusion: "" })).toEqual(["record", "read"]);
  });
});

describe("nextToRead", () => {
  it("skips the finished ones and the ones without a range", () => {
    const steps = { trace: "t1", from: "s1", to: "s1", stepIds: ["s1"] } as unknown as SubgoalEdit["steps"];
    const want = subgoal(false, steps);
    expect(nextToRead([subgoal(true, steps), subgoal(false), want])).toBe(want);
    expect(nextToRead([subgoal(true, steps), subgoal(false)])).toBeUndefined();
  });
});
