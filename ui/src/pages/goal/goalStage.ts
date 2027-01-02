import type { Goal } from "../../gen/ui/v1/ui_pb";
import type { RecordingStatus } from "../trace/useRecording";
import type { GoalEdits, SubgoalEdit } from "./goals";

/**
 * ゴールを進める順番の中で、いましていること（docs/decisions/0023-goal-driven-reading.md の 1）。record はトレースの記録、read は
 * サブゴールに分けて読むこと、conclude は結論を書いて閉じること。closed は閉じたゴール。
 */
export type GoalStage = "record" | "read" | "conclude" | "closed";

/** 進める順番。 */
export const goalStages: readonly Exclude<GoalStage, "closed">[] = ["record", "read", "conclude"];

/** traces のどれかが、いま記録の途中か。 */
export function recordingIn(traces: readonly string[], status: RecordingStatus): boolean {
  return status.state === "recording" && traces.includes(status.traceId);
}

/** 済みのサブゴールの数。 */
export function doneCount(subgoals: readonly SubgoalEdit[]): number {
  return subgoals.filter((s) => s.done).length;
}

/**
 * goal でいましていること。サブゴールと閉じたかは、保存していない入力（edits）で決める。トレースがないか、ゴールのトレースを
 * 記録の途中（recording）なら record、済んでいないサブゴールがあるか、サブゴールがなければ read、すべて済めば conclude。
 */
export function goalStage(
  goal: Pick<Goal, "traces">,
  edits: Pick<GoalEdits, "subgoals" | "closed">,
  recording: boolean,
): GoalStage {
  if (edits.closed) {
    return "closed";
  }
  if (goal.traces.length === 0 || recording) {
    return "record";
  }
  const { subgoals } = edits;
  return subgoals.length > 0 && doneCount(subgoals) === subgoals.length ? "conclude" : "read";
}

/** 済んでいない最初のサブゴールのうち、読む範囲を持つもの。なければ undefined。 */
export function nextToRead(subgoals: readonly SubgoalEdit[]): SubgoalEdit | undefined {
  return subgoals.find((s) => !s.done && s.steps);
}
