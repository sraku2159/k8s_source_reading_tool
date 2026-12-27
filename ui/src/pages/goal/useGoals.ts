import { useCallback } from "react";
import { useApi } from "../../api/ApiProvider";
import { useAction, useReloadable, type Loadable } from "../../api/loadable";
import type { Goal, Unreadable } from "../../gen/ui/v1/ui_pb";
import { describeGoalError } from "./goals";

/** ゴールの一覧の状態。並びはバックエンドのまま（書き換えた時刻の新しいものから）。unreadable は、一覧に入っていない読めないゴール。 */
export type GoalList = Loadable<{ goals: Goal[]; unreadable: Unreadable[] }>;

const listFailure = (err: unknown) => describeGoalError("ゴールの一覧の取得", err);

/**
 * ゴールの一覧を ListGoals で読む。create で CreateGoal を呼んで読み直し、作ったゴールの ID を返す（失敗したら
 * undefined）。actionError は最後に作れなかったときの文。
 */
export function useGoals() {
  const { goals } = useApi();
  const fetch = useCallback(
    (signal: AbortSignal) =>
      goals.listGoals({}, { signal }).then((res) => ({ goals: res.goals, unreadable: res.unreadable })),
    [goals],
  );
  const { value: list, reload } = useReloadable(fetch, listFailure);
  const { error: actionError, act } = useAction(describeGoalError, reload);
  const create = (title: string) =>
    act("ゴールの作成", () => goals.createGoal({ goal: { title: title.trim() } })).then((r) =>
      r.ok ? r.value.id : undefined,
    );
  return { list, create, actionError };
}
