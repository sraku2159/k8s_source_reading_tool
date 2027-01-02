import { Code, ConnectError } from "@connectrpc/connect";
import { useCallback, useRef, useState } from "react";
import { useApi } from "../../api/ApiProvider";
import { useFetched, type Loadable } from "../../api/loadable";
import type { Goal } from "../../gen/ui/v1/ui_pb";
import { describeGoalError, sameContent, withEdits, withTraces, type GoalEdits } from "./goals";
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

/** 読んだあとで、ほかの保存が先に入ったので、UpdateGoal が断ったエラーか。 */
const isConflict = (err: unknown) => ConnectError.from(err).code === Code.Aborted;

const readFailure = (err: unknown) => describeGoalError("ゴールの読み込み", err);

/**
 * id のゴールを読む。ブレークポイントと観測する箇所は替えない（替えるのは CurrentGoal の read）。run は書き換える項目を、
 * 読んだときのバージョンを添えて UpdateGoal で保存し、GetGoal で読み直したゴールを出す。ほかのタブが先に保存していたら
 * （aborted）、保存せずに conflict にする。このタブの前の保存と競合しただけなら（応答だけ届かなかったか、保存のあとの読み直しに
 * 失敗した）、読み直したバージョンで保存し直す。保存のあとの読み直しに失敗したら、保存した中身を出しておく。reload は GetGoal で
 * 読み直したゴールを出す（書きかけの中身は捨てる）。addTrace と refreshTraces は、トレースだけを替える。トレースが増えてもゴールの
 * バージョンは変わらないので、書きかけの中身はそのまま保存できる。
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

  // このタブが、最後に読んだあとで送り、保存先に入ったかもしれない中身。応答が届かなければ、入ったかどうかは分からない。
  const sent = useRef<readonly Goal[]>([]);

  const run = async (edits: GoalEdits) => {
    if (current.state !== "loaded") {
      return;
    }
    const next = withEdits(current.goal, edits);
    setSave({ id, value: { state: "saving" } });
    try {
      await update(next, current.goal.revision);
    } catch (err) {
      const conflict = isConflict(err);
      if (!conflict) {
        sent.current = [...sent.current, next];
      }
      setSave({
        id,
        value: conflict ? { state: "conflict" } : { state: "failed", failure: describeGoalError("ゴールの保存", err) },
      });
      return;
    }
    sent.current = [next];
    setSaved({ id, goal: next });
    await readAgain({ state: "saved" }, "保存したゴールの読み直し");
  };

  /**
   * next を、読んだときのバージョン revision を添えて保存する。競合したら読み直し、今の中身がこのタブの送ったもの（sent）なら、
   * ほかのタブの保存ではないので、そのバージョンで保存し直す。違えば競合のエラーをそのまま投げる。
   */
  const update = async (next: Goal, revision: string) => {
    try {
      await goals.updateGoal({ goal: next, revision });
    } catch (err) {
      if (!isConflict(err) || sent.current.length === 0) {
        throw err;
      }
      const read = requireGoal((await goals.getGoal({ id })).goal);
      if (!sent.current.some((goal) => sameContent(goal, read))) {
        throw err;
      }
      await goals.updateGoal({ goal: next, revision: read.revision });
    }
  };

  const reload = () => readAgain({ state: "idle" }, "ゴールの読み直し");

  // readAgain は GetGoal で読み直したゴールを出し、保存の状態を after にする。読めなければ action に失敗したと出す。
  const readAgain = async (after: SaveState, action: string) => {
    try {
      const res = await goals.getGoal({ id });
      setSaved({ id, goal: requireGoal(res.goal) });
      sent.current = [];
      setSave({ id, value: after });
    } catch (err) {
      setSave({ id, value: { state: "failed", failure: describeGoalError(action, err) } });
    }
  };

  /** 出しているゴールのトレースだけを替える。ほかの項目は前のままなので、書きかけのフォームは作り直さない。 */
  const showTraces = (change: (traces: readonly string[]) => readonly string[]) =>
    setSaved((prev) => {
      const shown = prev?.id === id ? prev.goal : read.state === "loaded" ? read.goal : undefined;
      return shown ? { id, goal: withTraces(shown, change(shown.traces)) } : prev;
    });

  /** 記録済みのトレース trace をこのゴールに入れる（AddGoalTrace）。失敗したら、その通知を返す。 */
  const addTrace = async (trace: string): Promise<FailureNotice | undefined> => {
    try {
      await goals.addGoalTrace({ goalId: id, traceId: trace });
    } catch (err) {
      return describeGoalError("トレースをゴールに入れる操作", err);
    }
    showTraces((traces) => (traces.includes(trace) ? traces : [...traces, trace]));
    return undefined;
  };

  /** このゴールのトレースだけを読み直す（記録を始めて、トレースが足されたとき）。読めなければ、前のトレースを出しておく。 */
  const refreshTraces = async () => {
    const res = await goals.getGoal({ id }).catch(() => undefined);
    if (res?.goal) {
      const { traces } = res.goal;
      showTraces(() => traces);
    }
  };

  return {
    goal: current,
    addTrace,
    refreshTraces,
    save: save?.id === id ? save.value : ({ state: "idle" } as SaveState),
    run,
    reload,
  };
}
