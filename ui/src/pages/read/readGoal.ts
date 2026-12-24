import type { Goal, GoalSubgoal, Trace } from "../../gen/ui/v1/ui_pb";
import type { PageGoal } from "../../ui/PageGoal";
import { rangeContains } from "../goal/subgoalDrafts";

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
  const start = (s: GoalSubgoal) => trace.steps.findIndex((t) => t.id === s.steps?.from || t.id === s.steps?.to);
  const containing = goal.subgoals.filter(
    (s) => s.steps !== undefined && s.steps.trace === trace.id && rangeContains(trace, s.steps, stepId),
  );
  const inner = containing.reduce<GoalSubgoal | undefined>(
    (best, s) => (best === undefined || start(s) > start(best) ? s : best),
    undefined,
  );
  return inner ?? goal.subgoals.find((s) => !s.done);
}

/** ゴールの並びに出す、読む画面のゴール。ゴールに結ばれていないトレースでは undefined（出さない）。 */
export function readPageGoal(goals: readonly Goal[], trace: Trace, stepId: string): PageGoal | undefined {
  const goal = goalOfTrace(goals, trace.id);
  if (!goal) {
    return undefined;
  }
  return { goalId: goal.id, title: goal.title, subgoal: currentSubgoal(goal, trace, stepId)?.title };
}
