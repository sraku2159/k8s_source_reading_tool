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

/** 保存の状態。 */
export type SaveState =
  { state: "idle" } | { state: "saving" } | { state: "saved" } | { state: "failed"; message: string };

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
 * id のゴールを開く（今のゴールにする）。save は書き換える項目を UpdateGoal で保存し、GetGoal で読み直した
 * ゴールを出す。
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
      await goals.updateGoal({ goal: withEdits(current.goal, edits) });
      const res = await goals.getGoal({ id });
      setSaved({ id, goal: requireGoal(res.goal) });
      setSave({ id, value: { state: "saved" } });
    } catch (err) {
      setSave({ id, value: { state: "failed", message: describeGoalError("ゴールの保存", err) } });
    }
  };

  return { goal: current, save: save?.id === id ? save.value : ({ state: "idle" } as SaveState), run };
}
