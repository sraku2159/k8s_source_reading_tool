import type { Goal, GoalSubgoal, Trace } from "../../gen/ui/v1/ui_pb";
import type { PageGoal } from "../../ui/PageGoal";
import { stepsInRange } from "../goal/stepRange";

/**
 * トレース traceId を結んだゴール。いくつかあれば開いているものを先にし、同じなら並び（ListGoals の、書き換えた時刻の
 * 新しいものから）の先のもの。どれにも結ばれていなければ undefined。
 */
export function goalOfTrace(goals: readonly Goal[], traceId: string): Goal | undefined {
  const bound = goals.filter((g) => g.traces.includes(traceId));
  return bound.find((g) => !g.closed) ?? bound[0];
}

/**
 * 読んでいるステップ stepId の今のサブゴール（docs/decisions/0023-goal-driven-reading.md の 1）。範囲にこのステップを
 * 含むサブゴールがあれば、そのうち範囲の始まりが一番後ろのもの（範囲が重なったときは内側のもの）。なければ、済みでない
 * 最初のサブゴール。範囲が指すトレースやステップがないものは、範囲がないものとして扱う。
 */
export function currentSubgoal(goal: Goal, trace: Trace, stepId: string): GoalSubgoal | undefined {
  const position = new Map(trace.steps.map((s, i) => [s.id, i]));
  const containing = goal.subgoals.flatMap((subgoal) => {
    const steps = subgoal.steps?.trace === trace.id ? stepsInRange(trace, subgoal.steps) : [];
    return steps.some((s) => s.id === stepId) ? [{ subgoal, start: position.get(steps[0].id) ?? 0 }] : [];
  });
  const inner = containing.reduce<{ subgoal: GoalSubgoal; start: number } | undefined>(
    (best, c) => (best === undefined || c.start > best.start ? c : best),
    undefined,
  );
  return inner?.subgoal ?? goal.subgoals.find((s) => !s.done);
}

/** ゴールの並びに出す、読む画面のゴール。ゴールに結ばれていないトレースでは undefined（出さない）。 */
export function readPageGoal(goals: readonly Goal[], trace: Trace, stepId: string): PageGoal | undefined {
  const goal = goalOfTrace(goals, trace.id);
  if (!goal) {
    return undefined;
  }
  return { goalId: goal.id, title: goal.title, subgoal: currentSubgoal(goal, trace, stepId)?.title };
}
