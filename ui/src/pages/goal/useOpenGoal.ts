import { Code, ConnectError } from "@connectrpc/connect";
import { useCallback, useState } from "react";
import { useApi } from "../../api/ApiProvider";
import type { GoalClient } from "../../api/client";
import { useFetched, type Loadable } from "../../api/loadable";
import { UnsavedProbesSchema, type Goal, type GoalBreakpointFailure, type UnsavedProbes } from "../../gen/ui/v1/ui_pb";
import { changeNote, type ChangeNote } from "../probes/changeNote";
import { describeGoalError, withEdits, type GoalEdits } from "./goals";

/**
 * 開いたゴール。opened は今のゴールにできたか（ブレークポイントを使えない起動のしかたと、外れる観測する箇所の変更が
 * あるときは、今のゴールにせずに読む）。failures は、開いたときに今置けなかったブレークポイントの場所。
 * unsaved は、開くと外れる観測する箇所の変更（どのゴールにも残していない分）で、そのために開かなかったときだけ持つ。
 * probeNote は、観測する箇所をこのゴールのものに替えたが、記録の途中のトレースに反映できなかったものの説明。すべて反映したら undefined。
 */
export interface OpenedGoal {
  goal: Goal;
  opened: boolean;
  failures: GoalBreakpointFailure[];
  unsaved?: UnsavedProbes;
  probeNote: ChangeNote | undefined;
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
 * id のゴールを OpenGoal で今のゴールにして読む。OpenGoal が failed_precondition なら、GetGoal で読むだけにする。
 * 誤りの詳細に UnsavedProbes があれば（開くと外れる観測する箇所の変更がある。docs/decisions/0031-goal-store.md）、
 * それを unsaved に入れる。なければ、ブレークポイントを使えない起動のしかた。discard なら、外れる分を外して開く。
 */
async function openGoal(goals: GoalClient, id: string, discard: boolean, signal: AbortSignal): Promise<OpenedGoal> {
  let unsaved: UnsavedProbes | undefined;
  try {
    const res = await goals.openGoal({ id, discardUnsavedProbes: discard }, { signal });
    return {
      goal: requireGoal(res.goal),
      opened: true,
      failures: res.failures,
      probeNote: changeNote(res.probeChange),
    };
  } catch (err) {
    const e = ConnectError.from(err);
    if (e.code !== Code.FailedPrecondition) {
      throw err;
    }
    unsaved = e.findDetails(UnsavedProbesSchema)[0];
  }
  const res = await goals.getGoal({ id }, { signal });
  return { goal: requireGoal(res.goal), opened: false, failures: [], unsaved, probeNote: undefined };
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
 * 読み直したゴールを出す（書きかけの中身は捨てる）。discardAndOpen は、外れる観測する箇所の変更を外して開き直す。
 */
export function useOpenGoal(id: string) {
  const { goals } = useApi();
  // discarded は、外れる観測する箇所の変更を外して開くと選んだゴールの ID。選ぶと読み直す。
  const [discarded, setDiscarded] = useState<string>();
  const discard = discarded === id;
  const fetch = useCallback((signal: AbortSignal) => openGoal(goals, id, discard, signal), [goals, id, discard]);
  const opened: Loadable<OpenedGoal> = useFetched(`${id}:${String(discard)}`, fetch, openFailure);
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

  // discardAndOpen は、外れる観測する箇所の変更を外して、このゴールを開き直す。
  const discardAndOpen = () => setDiscarded(id);

  return {
    goal: current,
    save: save?.id === id ? save.value : ({ state: "idle" } as SaveState),
    run,
    reload,
    discardAndOpen,
  };
}
