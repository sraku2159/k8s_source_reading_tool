import type { Params } from "react-router";

/** ルートの handle に置く、ゴールの文を作る関数（routing.ts の PageRoute.goal）。 */
export interface GoalHandle {
  goal: (params: Params) => string;
}

/** ゴールの一覧の1行。to はそのゴールに戻るときに開く URL。 */
export interface Goal {
  id: string;
  label: string;
  to: string;
}

/** useMatches が返す1件のうち、ゴールを作るのに使う部分。 */
export interface GoalMatch {
  id: string;
  pathname: string;
  params: Params;
  handle: unknown;
}

function hasGoal(handle: unknown): handle is GoalHandle {
  return typeof (handle as GoalHandle | undefined)?.goal === "function";
}

/**
 * 開いているルートの並びから、外側から順のゴールの一覧を作る。最後が今のゴール。
 * - 同じ URL のルートが続くとき（親と index）は、最後のものだけを残す。
 * - 一番外のルート（全体図）は、今のゴールのときだけ出す。ほかのページでは、どのページにも共通で手がかりにならない。
 */
export function goalTrail(matches: readonly GoalMatch[]): Goal[] {
  const withGoal = matches.filter((m) => hasGoal(m.handle));
  const goals = withGoal
    .filter((m, i) => withGoal[i + 1]?.pathname !== m.pathname)
    .map((m) => ({ id: m.id, label: (m.handle as GoalHandle).goal(m.params), to: m.pathname }));
  return goals.length > 1 ? goals.slice(1) : goals;
}
