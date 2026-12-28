import { createContext, use, useCallback, useEffect, useMemo, useState, type ReactNode } from "react";
import { Code, ConnectError } from "@connectrpc/connect";
import { useApi, useDropped } from "../../api/ApiProvider";
import { useReloadable, type Loadable } from "../../api/loadable";
import { UnsavedProbesSchema, type Goal, type GoalBreakpointFailure, type UnsavedProbes } from "../../gen/ui/v1/ui_pb";
import { changeNote, type ChangeNote } from "../probes/changeNote";
import { describeGoalError } from "./goals";
import type { FailureNotice } from "../../api/failure";

/*
 * 読んでいるゴール（バックエンドの今のゴール。docs/decisions/0031-goal-store.md の「今のゴールを選ぶ操作とやめる操作」）。
 * ブレークポイントと観測する箇所は、読んでいるゴールのものになる。ゴールのページを開いただけでは替えず、「このゴールで読む」を
 * 押したときに read で替え、「やめる」を押したときに leave でなくす。画面の上の表示と、ゴールのページが同じものを見られるように、
 * Layout が1つだけ持つ。
 */

/**
 * read の結果。opened は、読んでいるゴールにしたこと（failures は今置けなかったブレークポイント、probeNote は記録の途中の
 * トレースに反映できなかった観測する箇所）。unsaved は、どのゴールにも残していない観測する箇所の変更が外れるので、替えなかった
 * こと。unavailable は、ブレークポイントを使えない起動のしかた。
 */
export type ReadResult =
  | { state: "opened"; failures: GoalBreakpointFailure[]; probeNote: ChangeNote | undefined }
  | { state: "unsaved"; probes: UnsavedProbes }
  | { state: "unavailable" }
  | { state: "failed"; failure: FailureNotice };

/** leave の結果のうち、知らせるもの。ない（すべて済んだ）ときは undefined。 */
export type LeaveNotice = { state: "failed"; failure: FailureNotice } | { state: "not-applied"; note: ChangeNote };

export interface CurrentGoalValue {
  current: Loadable<{ goal: Goal | undefined }>;
  /** 替えたか、替わったかもしれない（イベントが欠けた）回数。ブレークポイントと観測する箇所の一覧が、そのあとに読み直すのに使う。 */
  changes: number;
  /** read か leave の途中か。 */
  busy: boolean;
  leaveNotice: LeaveNotice | undefined;
  read: (id: string, discardUnsavedProbes: boolean) => Promise<ReadResult>;
  leave: () => Promise<void>;
}

const nothing: CurrentGoalValue = {
  current: { state: "loaded", goal: undefined },
  changes: 0,
  busy: false,
  leaveNotice: undefined,
  read: () => Promise.resolve({ state: "unavailable" }),
  leave: () => Promise.resolve(),
};

const CurrentGoalContext = createContext<CurrentGoalValue>(nothing);

/** 読んでいるゴールと、それを替える操作。範囲の外（部品だけのテストなど）では、ないものとして扱う。 */
export const useCurrentGoal = (): CurrentGoalValue => use(CurrentGoalContext);

const loadFailure = (err: unknown) => describeGoalError("読んでいるゴールの取得", err);

/**
 * 読んでいるゴールを持つ範囲。Layout が置く。ほかのタブで替えたことはイベントで届かないので、ページを移ったとき（pathname が
 * 変わったとき）と、このタブに戻ったときに読み直す。イベントが欠けたとき（バックエンドが起動し直したときも含む）にも読み直す。
 */
export function CurrentGoalProvider({ pathname, children }: { pathname: string; children: ReactNode }) {
  const { goals } = useApi();
  const fetch = useCallback(
    (signal: AbortSignal) => goals.getCurrentGoal({}, { signal }).then((res) => ({ goal: res.goal })),
    [goals],
  );
  const { value: current, reload } = useReloadable(fetch, loadFailure);
  const [changes, setChanges] = useState(0);
  const [busy, setBusy] = useState(false);
  const [leaveNotice, setLeaveNotice] = useState<LeaveNotice>();

  useEffect(() => {
    reload();
  }, [pathname, reload]);
  useEffect(() => {
    window.addEventListener("focus", reload);
    return () => window.removeEventListener("focus", reload);
  }, [reload]);

  // バックエンドは今のゴールを覚えているだけなので、起動し直すと、どのゴールも読んでいないことになり、観測する箇所も組み込みのものに
  // 戻る。
  useDropped(() => {
    setChanges((n) => n + 1);
    reload();
  });

  const value = useMemo((): CurrentGoalValue => {
    const change = async <R,>(run: () => Promise<R>): Promise<R> => {
      setBusy(true);
      setLeaveNotice(undefined);
      try {
        return await run();
      } finally {
        setBusy(false);
        setChanges((n) => n + 1);
        reload();
      }
    };
    return {
      current,
      changes,
      busy,
      leaveNotice,
      read: (id, discardUnsavedProbes) =>
        change(() =>
          goals.openGoal({ id, discardUnsavedProbes }).then(
            (res): ReadResult => ({
              state: "opened",
              failures: res.failures,
              probeNote: changeNote(res.probeChange),
            }),
            readFailure,
          ),
        ),
      leave: () =>
        change(() =>
          goals.leaveGoal({}).then(
            (res) => {
              const note = changeNote(res.probeChange);
              setLeaveNotice(note ? { state: "not-applied", note } : undefined);
            },
            (err: unknown) =>
              setLeaveNotice({ state: "failed", failure: describeGoalError("読んでいるゴールをやめること", err) }),
          ),
        ),
    };
  }, [goals, current, changes, busy, leaveNotice, reload]);
  return <CurrentGoalContext value={value}>{children}</CurrentGoalContext>;
}

/** OpenGoal のエラーを、画面での扱いに分ける。failed_precondition は、詳細に UnsavedProbes があるかで分ける。 */
function readFailure(err: unknown): ReadResult {
  const e = ConnectError.from(err);
  if (e.code !== Code.FailedPrecondition) {
    return { state: "failed", failure: describeGoalError("ゴールの切り替え", err) };
  }
  const probes = e.findDetails(UnsavedProbesSchema)[0];
  return probes ? { state: "unsaved", probes } : { state: "unavailable" };
}
