import { create, equals } from "@bufbuild/protobuf";
import { Code } from "@connectrpc/connect";
import { failureNotice, type FailureNotice, type FailureReasons } from "../../api/failure";
import {
  GoalSchema,
  GoalStepRangeSchema,
  GoalSubgoalSchema,
  type Goal,
  type GoalBreakpointFailure,
  type GoalStepRange,
  type TraceSummary,
  type UnsavedProbes,
} from "../../gen/ui/v1/ui_pb";
import { parsePanel } from "../../ui/sidePanel";
import { describeLocation, placeReasonText } from "../breakpoint/breakpoints";
import { pointAfterFunction } from "../probes/probes";
import { sortNewestFirst } from "../trace/traceList";
import { shortFunction } from "../../api/functionName";

/** ゴールの一覧のページの URL。 */
export function goalsUrl(): string {
  return "/goals";
}

/** ゴールのページの URL。 */
export function goalUrl(id: string): string {
  return `/goals/${encodeURIComponent(id)}`;
}

/** URL の検索の項目の名前。送信のページで、記録したトレースを入れるゴールの ID（SubmitObjectRequest.goal_id）。 */
export const goalParam = "goal";

/** ゴール id の YAML を送る、送信のページの URL（docs/decisions/0031-goal-store.md の「トレースをゴールに結ぶ」）。 */
export function goalSubmitUrl(id: string): string {
  return `/submit?${new URLSearchParams({ [goalParam]: id }).toString()}`;
}

/** goal に、トレースの並び traces を入れたもの。ほかの項目とバージョン（revision）は前のまま。 */
export function withTraces(goal: Goal, traces: readonly string[]): Goal {
  return { ...goal, traces: [...traces] };
}

/** ids にないトレースの要約を、始めた時刻の新しいものから順に返す。 */
export function tracesOutside(summaries: readonly TraceSummary[], ids: readonly string[]): TraceSummary[] {
  const known = new Set(ids);
  return sortNewestFirst(summaries.filter((s) => !known.has(s.id)));
}

/** ゴールのトレースの一覧の1行。summary は一覧で見つかったときだけ持つ（見つからなければ消されたトレース）。 */
export interface GoalTraceRow<S> {
  id: string;
  summary?: S;
}

/** ゴールのトレースの ID を、足した順のまま、一覧で見つかった要約と組にする。同じ ID は1行にする。 */
export function goalTraceRows<S extends { id: string }>(
  ids: readonly string[],
  summaries: readonly S[],
): GoalTraceRow<S>[] {
  const byId = new Map(summaries.map((s) => [s.id, s]));
  return [...new Set(ids)].map((id) => ({ id, summary: byId.get(id) }));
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

/**
 * ゴールのページで書き換えるサブゴール1つ（docs/decisions/0023-goal-driven-reading.md の 1）。note は下書きの説明で、
 * このページでは書き換えずに残す。steps はトレースから下書きしたサブゴールのステップの範囲で、手で足したものは持たない。
 */
export interface SubgoalEdit {
  /** バックエンドが付けた ID。まだ保存していないサブゴールにはない。 */
  id?: string;
  title: string;
  done: boolean;
  note: string;
  steps?: GoalStepRange;
}

/** ゴールのページで書き換える項目。 */
export interface GoalEdits {
  title: string;
  object: string;
  note: string;
  /** ゴールを閉じるときに書く結論。 */
  conclusion: string;
  /** ゴールを閉じるか。false で保存すると、閉じたゴールも開き直す。 */
  closed: boolean;
  subgoals: readonly SubgoalEdit[];
}

/** goal の書き換える項目。ゴールのページのフォームの最初の中身。 */
export function editsOf(goal: Goal): GoalEdits {
  return {
    title: goal.title,
    object: goal.object,
    note: goal.note,
    conclusion: goal.conclusion,
    closed: goal.closed,
    subgoals: goal.subgoals.map((s) => ({ id: s.id, title: s.title, done: s.done, note: s.note, steps: s.steps })),
  };
}

/** サブゴールの並びの終わりに、空のサブゴールを足す。 */
export function addSubgoal(subgoals: readonly SubgoalEdit[]): SubgoalEdit[] {
  return [...subgoals, { title: "", done: false, note: "" }];
}

/** サブゴールの並びから index 番目を消す。 */
export function removeSubgoal(subgoals: readonly SubgoalEdit[], index: number): SubgoalEdit[] {
  return subgoals.filter((_, i) => i !== index);
}

/** サブゴールの並びの index 番目を、patch で書き換える。 */
export function updateSubgoal(
  subgoals: readonly SubgoalEdit[],
  index: number,
  patch: Partial<SubgoalEdit>,
): SubgoalEdit[] {
  return subgoals.map((s, i) => (i === index ? { ...s, ...patch } : s));
}

/** 保存できるか。ゴールの文とすべてのサブゴールの文が空白だけでない（バックエンドの UpdateGoal も同じことを確かめる）。 */
export function canSave(edits: GoalEdits): boolean {
  return isValidTitle(edits.title) && edits.subgoals.every((s) => isValidTitle(s.title));
}

/** goal の書き換える項目だけを edits にした、新しいゴール。ほかの項目（トレース、ブレークポイントなど）は前のまま。 */
export function withEdits(goal: Goal, edits: GoalEdits): Goal {
  return {
    ...goal,
    title: edits.title.trim(),
    object: edits.object,
    note: edits.note,
    conclusion: edits.conclusion,
    closed: edits.closed,
    subgoals: edits.subgoals.map((s) =>
      create(GoalSubgoalSchema, { id: s.id, title: s.title.trim(), done: s.done, note: s.note, steps: s.steps }),
    ),
  };
}

const sameSubgoals = (a: readonly SubgoalEdit[], b: readonly SubgoalEdit[]) =>
  a.length === b.length &&
  a.every(
    (s, i) =>
      s.title.trim() === b[i].title && s.done === b[i].done && s.note === b[i].note && sameSteps(s.steps, b[i].steps),
  );

const sameSteps = (a: GoalStepRange | undefined, b: GoalStepRange | undefined) =>
  a === b || (a !== undefined && b !== undefined && equals(GoalStepRangeSchema, a, b));

/** goal と edits で、書き換える項目が違うか（保存するものがあるか）。 */
export function hasChanges(goal: Goal, edits: GoalEdits): boolean {
  return (
    goal.title !== edits.title.trim() ||
    goal.object !== edits.object ||
    goal.note !== edits.note ||
    goal.conclusion !== edits.conclusion ||
    goal.closed !== edits.closed ||
    !sameSubgoals(edits.subgoals, editsOf(goal).subgoals)
  );
}

/**
 * UpdateGoal で書き換える項目が、a と b で同じか。UpdateGoal で変わらない項目（バックエンドが決める時刻とバージョン、ほかの操作で変わる
 * トレース、ブレークポイント、スナップショット）は比べない。a は保存するために送った中身で、ID のないサブゴールには、保存したときに
 * バックエンドが ID を付けるので、その ID も比べない。
 */
export function sameContent(a: Goal, b: Goal): boolean {
  const { createdAt, updatedAt, traces, breakpoints, snapshots, revision } = a;
  const subgoals = b.subgoals.map((s, i) => (a.subgoals[i]?.id === "" ? { ...s, id: "" } : s));
  return equals(GoalSchema, a, { ...b, subgoals, createdAt, updatedAt, traces, breakpoints, snapshots, revision });
}

/** 読んでいるゴールをやめると何が起きるか。 */
export const leaveEffect =
  "やめると、置いてあるブレークポイントを外して（止まっているコンポーネントは動き出します）、観測する箇所を組み込みのものに戻します。どちらもこのゴールには残り、「このゴールで読む」でまた置き直せます。";

/** ゴールを開いたときに置けなかったブレークポイントの1行（例: kube-apiserver の main.go:10: 理由）。場所がなければ理由だけ。元のエラーは含めない。 */
export function describeFailure(f: GoalBreakpointFailure): string {
  const reason = placeReasonText(f.reason);
  if (!f.breakpoint) {
    return reason;
  }
  return `${f.breakpoint.component} の ${describeLocation(f.breakpoint.location)}: ${reason}`;
}

/**
 * ゴールを読み始めると外れる観測する箇所の変更 u の、1行ずつの説明。足した定義（関数と観測する位置も添える）、外した組み込みの
 * 定義の順。例: 「足した kube-controller-manager の my-sync（syncDeployment の入口）」。
 */
export function describeUnsavedProbes(u: UnsavedProbes): string[] {
  return [
    ...u.added.map((d) => `足した ${d.component} の ${d.id}（${shortFunction(d.function)}${pointAfterFunction(d)}）`),
    ...u.removed.map((r) => `外した ${r.component} の ${r.id}`),
  ];
}

/** ゴールの操作のエラーの種類ごとの説明。 */
const codeDescriptions: FailureReasons = {
  [Code.FailedPrecondition]: "ゴールを残す場所がない起動のしかたです",
  [Code.NotFound]: "ゴールが見つかりません。すでに消えているかもしれません",
  [Code.InvalidArgument]: "ゴールの文が空か、同じトレースやブレークポイントが2回入っています",
};

/** ゴールの操作 action（例: ゴールの保存）に失敗したときの文。 */
export function describeGoalError(action: string, err: unknown): FailureNotice {
  return failureNotice(action, err, codeDescriptions);
}
