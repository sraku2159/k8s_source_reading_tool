import { describe, expect, it } from "vitest";
import { goalTrail, type GoalMatch } from "./goals";

const match = (id: string, pathname: string, goal?: (p: Record<string, string | undefined>) => string): GoalMatch => ({
  id,
  pathname,
  params: { traceId: "t1", stepId: "s25" },
  handle: goal ? { goal } : undefined,
});

const root = match("root", "/", () => "クラスタの様子を見る");

describe("goalTrail", () => {
  it("shows the overview goal alone on the overview", () => {
    expect(goalTrail([root, match("overview", "/", () => "クラスタの様子を見る")])).toEqual([
      { id: "overview", label: "クラスタの様子を見る", to: "/" },
    ]);
  });

  it("leaves out the overview goal on other pages and keeps the index over its parent", () => {
    const goals = goalTrail([
      root,
      match("traces", "/traces", () => "読むトレースを選ぶ"),
      match("trace", "/traces/t1", (p) => `トレース ${p.traceId} を読む`),
      match("step", "/traces/t1/steps/s25", (p) => `ステップ ${p.stepId} を調べる`),
    ]);
    expect(goals.map((g) => g.label)).toEqual(["読むトレースを選ぶ", "トレース t1 を読む", "ステップ s25 を調べる"]);
    expect(goals.map((g) => g.to)).toEqual(["/traces", "/traces/t1", "/traces/t1/steps/s25"]);
  });

  it("skips routes without a goal", () => {
    const goals = goalTrail([root, match("x", "/x"), match("list", "/traces", () => "読むトレースを選ぶ")]);
    expect(goals.map((g) => g.id)).toEqual(["list"]);
  });
});
