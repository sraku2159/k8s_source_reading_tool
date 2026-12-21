import { useCallback } from "react";
import { useApi } from "../../api/ApiProvider";
import { useFetched, type Loadable } from "../../api/loadable";
import type { Goal } from "../../gen/ui/v1/ui_pb";
import { describeGoalError } from "../goal/goals";

/** 送信のページで、記録したトレースを入れるゴール。ゴールなしで開いたときは goal を持たない。 */
export type SubmitGoal = Loadable<{ goal?: Goal }>;

const failure = (err: unknown) => describeGoalError("ゴールの取得", err);

/** 送信のページを開いたゴール id を GetGoal で読む。id が空なら読まずに、ゴールなしとして返す。 */
export function useSubmitGoal(id: string): SubmitGoal {
  const { goals } = useApi();
  const fetch = useCallback(
    (signal: AbortSignal) =>
      id === "" ? Promise.resolve({}) : goals.getGoal({ id }, { signal }).then((res) => ({ goal: res.goal })),
    [goals, id],
  );
  return useFetched(id, fetch, failure);
}
