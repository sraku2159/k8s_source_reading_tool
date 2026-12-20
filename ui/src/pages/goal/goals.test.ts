import { create } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import { GoalBreakpointFailureSchema, GoalSchema } from "../../gen/ui/v1/ui_pb";
import {
  describeFailure,
  goalUrl,
  hasChanges,
  isValidTitle,
  parseGoalPanel,
  subgoalProgress,
  withEdits,
} from "./goals";

const goal = create(GoalSchema, {
  id: "g1",
  title: "Pod を増やすのはだれか",
  object: "kind: Deployment",
  note: "メモ",
  traces: ["t1"],
  subgoals: [
    { title: "a", done: true },
    { title: "b", done: false },
  ],
});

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

  it("replaces only the edited fields and trims the title", () => {
    const edited = withEdits(goal, { title: "  新しい文 ", object: "", note: "書いた" });
    expect(edited).toMatchObject({ id: "g1", title: "新しい文", object: "", note: "書いた", traces: ["t1"] });
    expect(goal.title).toBe("Pod を増やすのはだれか");
  });

  it("finds changes ignoring spaces around the title", () => {
    expect(hasChanges(goal, { title: ` ${goal.title} `, object: goal.object, note: goal.note })).toBe(false);
    expect(hasChanges(goal, { title: goal.title, object: goal.object, note: "別" })).toBe(true);
  });

  it("describes a breakpoint that could not be placed", () => {
    const f = create(GoalBreakpointFailureSchema, {
      breakpoint: { component: "kube-apiserver", location: { file: "main.go", line: 10n } },
      message: "動いていません",
    });
    expect(describeFailure(f)).toBe("kube-apiserver の main.go:10: 動いていません");
    expect(describeFailure(create(GoalBreakpointFailureSchema, { message: "理由" }))).toBe("理由");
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
