import { Code, ConnectError } from "@connectrpc/connect";
import { useCallback, useState } from "react";
import { useApi } from "../../api/ApiProvider";
import { useFetched, type Loadable } from "../../api/loadable";
import type { Goal } from "../../gen/ui/v1/ui_pb";
import { describeGoalError, withEdits, type GoalEdits } from "./goals";
import type { FailureNotice } from "../../api/failure";

/**
 * 保存の状態。conflict は、読んだあとでほかのタブがこのゴールを先に保存したので、保存しなかったこと
 * （UpdateGoal の aborted。docs/decisions/0031-goal-store.md の「同じゴールを2つのタブから書き換えたとき」）。
 */
export type SaveState =
  | { state: "idle" }
  | { state: "saving" }
  | { state: "saved" }
  | { state: "conflict" }
  | { state: "failed"; failure: FailureNotice };

function requireGoal(goal: Goal | undefined): Goal {
  if (!goal) {
    throw new Error("応答にゴールがありません");
  }
  return goal;
}

const readFailure = (err: unknown) => describeGoalError("ゴールの読み込み", err);

/**
 * id のゴールを読む。ブレークポイントと観測する箇所は替えない（替えるのは CurrentGoal の read）。run は書き換える項目を、
 * 読んだときのバージョンを添えて UpdateGoal で保存し、GetGoal で読み直したゴールを出す。ほかのタブが先に保存していたら
 * （aborted）、保存せずに conflict にする。reload は GetGoal で読み直したゴールを出す（書きかけの中身は捨てる）。
 */
export function useGoal(id: string) {
  const { goals } = useApi();
  const fetch = useCallback(
    (signal: AbortSignal) => goals.getGoal({ id }, { signal }).then((res) => ({ goal: requireGoal(res.goal) })),
    [goals, id],
  );
  const read: Loadable<{ goal: Goal }> = useFetched(id, fetch, readFailure);
  const [saved, setSaved] = useState<{ id: string; goal: Goal }>();
  const [save, setSave] = useState<{ id: string; value: SaveState }>();

  const current: Loadable<{ goal: Goal }> =
    read.state === "loaded" && saved?.id === id ? { state: "loaded", goal: saved.goal } : read;

  const run = async (edits: GoalEdits) => {
    if (current.state !== "loaded") {
      return;
    }
    setSave({ id, value: { state: "saving" } });
    try {
      await goals.updateGoal({ goal: withEdits(current.goal, edits), revision: current.goal.revision });
    } catch (err) {
      const conflict = ConnectError.from(err).code === Code.Aborted;
      setSave({
        id,
        value: conflict ? { state: "conflict" } : { state: "failed", failure: describeGoalError("ゴールの保存", err) },
      });
      return;
    }
    await readAgain({ state: "saved" }, "保存したゴールの読み直し");
  };

  const reload = () => readAgain({ state: "idle" }, "ゴールの読み直し");

  // readAgain は GetGoal で読み直したゴールを出し、保存の状態を after にする。読めなければ action に失敗したと出す。
  const readAgain = async (after: SaveState, action: string) => {
    try {
      const res = await goals.getGoal({ id });
      setSaved({ id, goal: requireGoal(res.goal) });
      setSave({ id, value: after });
    } catch (err) {
      setSave({ id, value: { state: "failed", failure: describeGoalError(action, err) } });
    }
  };

  return {
    goal: current,
    save: save?.id === id ? save.value : ({ state: "idle" } as SaveState),
    run,
    reload,
  };
}
