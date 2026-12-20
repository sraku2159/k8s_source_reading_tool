import { Code } from "@connectrpc/connect";
import { failureMessage, type FailureReasons } from "../../api/failure";
import type { Goal, GoalBreakpointFailure } from "../../gen/ui/v1/ui_pb";
import { parsePanel } from "../../ui/sidePanel";
import { describeLocation } from "../breakpoint/breakpoints";

/** ゴールの一覧のページの URL。 */
export function goalsUrl(): string {
  return "/goals";
}

/** ゴールのページの URL。 */
export function goalUrl(id: string): string {
  return `/goals/${encodeURIComponent(id)}`;
}

/**
 * ゴールのページの横のパネルのタブ（docs/decisions/0023-goal-driven-reading.md の 6）。breakpoints はブレークポイント、
 * snapshots はスナップショット。データを送る前にブレークポイントを置き、記録の途中にスナップショットを取るのに使う。
 */
export type GoalPanel = "breakpoints" | "snapshots";

/** タブの並び（表示する順）。 */
export const goalPanels: readonly [GoalPanel, ...GoalPanel[]] = ["breakpoints", "snapshots"];

/** タブの見出し。 */
export const goalPanelLabels: Readonly<Record<GoalPanel, string>> = {
  breakpoints: "ブレークポイント",
  snapshots: "スナップショット",
};

/** クエリの値をタブにする。知らない値や、ないときは breakpoints。 */
export function parseGoalPanel(value: string | null): GoalPanel {
  return parsePanel(goalPanels, value);
}

/** ゴールの文として使えるか（空白だけでない）。バックエンドの CreateGoal と UpdateGoal も同じことを確かめる。 */
export function isValidTitle(title: string): boolean {
  return title.trim() !== "";
}

/** サブゴールの進み具合の表示（例: サブゴール 1/3 済み）。サブゴールがなければ空。 */
export function subgoalProgress(goal: Goal): string {
  if (goal.subgoals.length === 0) {
    return "";
  }
  const done = goal.subgoals.filter((s) => s.done).length;
  return `サブゴール ${done}/${goal.subgoals.length} 済み`;
}

/** ゴールのページで書き換える項目。 */
export interface GoalEdits {
  title: string;
  object: string;
  note: string;
}

/** goal の書き換える項目だけを edits にした、新しいゴール。ほかの項目（トレース、ブレークポイントなど）は前のまま。 */
export function withEdits(goal: Goal, edits: GoalEdits): Goal {
  return { ...goal, title: edits.title.trim(), object: edits.object, note: edits.note };
}

/** goal と edits で、書き換える項目が違うか（保存するものがあるか）。 */
export function hasChanges(goal: Goal, edits: GoalEdits): boolean {
  return goal.title !== edits.title.trim() || goal.object !== edits.object || goal.note !== edits.note;
}

/** ゴールを開いたときに置けなかったブレークポイントの1行（例: kube-apiserver の main.go:10: 理由）。場所がなければ理由だけ。 */
export function describeFailure(f: GoalBreakpointFailure): string {
  if (!f.breakpoint) {
    return f.message;
  }
  return `${f.breakpoint.component} の ${describeLocation(f.breakpoint.location)}: ${f.message}`;
}

/** ゴールの操作の誤りの種類ごとの説明。 */
const codeDescriptions: FailureReasons = {
  [Code.FailedPrecondition]: "ゴールを残す場所がない起動のしかたです",
  [Code.NotFound]: "ゴールが見つかりません。すでに消えているかもしれません",
  [Code.InvalidArgument]: "ゴールの文が空か、同じトレースやブレークポイントが2回入っています",
};

/** ゴールの操作 action（例: ゴールの保存）に失敗したときの文。 */
export function describeGoalError(action: string, err: unknown): string {
  return failureMessage(action, err, codeDescriptions);
}
