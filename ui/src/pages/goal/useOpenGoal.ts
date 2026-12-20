import { Code, ConnectError } from "@connectrpc/connect";
import { useCallback, useState } from "react";
import { useApi } from "../../api/ApiProvider";
import type { GoalClient } from "../../api/client";
import { useFetched, type Loadable } from "../../api/loadable";
import type { Goal, GoalBreakpointFailure } from "../../gen/ui/v1/ui_pb";
import { describeGoalError, withEdits, type GoalEdits } from "./goals";

/**
 * 開いたゴール。opened は今のゴールにできたか（ブレークポイントを使えない起動のしかたでは、今のゴールにせずに読む）。
 * failures は、開いたときに今置けなかったブレークポイントの場所。
 */
export interface OpenedGoal {
  goal: Goal;
  opened: boolean;
  failures: GoalBreakpointFailure[];
}

/**
 * 保存の状態。conflict は、読んだあとでほかのタブがこのゴールを先に保存したので、保存しなかったこと
 * （UpdateGoal の aborted。docs/decisions/0031-goal-store.md の「同じゴールを2つのタブから書き換えたとき」）。
 */
export type SaveState =
  | { state: "idle" }
  | { state: "saving" }
  | { state: "saved" }
  | { state: "conflict" }
  | { state: "failed"; message: string };

/**
 * id のゴールを OpenGoal で今のゴールにして読む。OpenGoal が failed_precondition（ブレークポイントを使えない起動の
 * しかた）なら、GetGoal で読むだけにする。
 */
async function openGoal(goals: GoalClient, id: string, signal: AbortSignal): Promise<OpenedGoal> {
  try {
    const res = await goals.openGoal({ id }, { signal });
    return { goal: requireGoal(res.goal), opened: true, failures: res.failures };
  } catch (err) {
    if (ConnectError.from(err).code !== Code.FailedPrecondition) {
      throw err;
    }
  }
  const res = await goals.getGoal({ id }, { signal });
  return { goal: requireGoal(res.goal), opened: false, failures: [] };
}

function requireGoal(goal: Goal | undefined): Goal {
  if (!goal) {
    throw new Error("応答にゴールがありません");
  }
  return goal;
}

const openFailure = (err: unknown) => describeGoalError("ゴールの読み込み", err);

/**
 * id のゴールを開く（今のゴールにする）。run は書き換える項目を、読んだときの版を添えて UpdateGoal で保存し、GetGoal で
 * 読み直したゴールを出す。ほかのタブが先に保存していたら（aborted）、保存せずに conflict にする。reload は GetGoal で
 * 読み直したゴールを出す（書きかけの中身は捨てる）。
 */
export function useOpenGoal(id: string) {
  const { goals } = useApi();
  const fetch = useCallback((signal: AbortSignal) => openGoal(goals, id, signal), [goals, id]);
  const opened: Loadable<OpenedGoal> = useFetched(id, fetch, openFailure);
  const [saved, setSaved] = useState<{ id: string; goal: Goal }>();
  const [save, setSave] = useState<{ id: string; value: SaveState }>();

  const current: Loadable<OpenedGoal> =
    opened.state === "loaded" && saved?.id === id ? { ...opened, goal: saved.goal } : opened;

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
        value: conflict ? { state: "conflict" } : { state: "failed", message: describeGoalError("ゴールの保存", err) },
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
      setSave({ id, value: { state: "failed", message: describeGoalError(action, err) } });
    }
  };

  return { goal: current, save: save?.id === id ? save.value : ({ state: "idle" } as SaveState), run, reload };
}
