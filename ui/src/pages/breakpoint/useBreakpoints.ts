import { useCallback, useEffect, useReducer, useState } from "react";
import { useApi, useDropped, useEvents } from "../../api/ApiProvider";
import { useAction } from "../../api/loadable";
import type { Breakpoint, BreakpointLocation } from "../../gen/ui/v1/ui_pb";
import { useCurrentGoal } from "../goal/CurrentGoal";
import {
  applyChangedBreakpoint,
  describeBreakpointError,
  describeBreakpointFailure,
  reduceStops,
  type Stops,
} from "./breakpoints";
import type { FailureNotice } from "../../api/failure";

/** 置いたブレークポイントの一覧の状態。 */
export type BreakpointList =
  { state: "loading" } | { state: "failed"; failure: FailureNotice } | { state: "loaded"; breakpoints: Breakpoint[] };

/**
 * ブレークポイントの一覧と、止まっているコンポーネント。開いたときに ListBreakpoints で読み、止まったことと
 * 続きを実行し始めたこと、ブレークポイントの状態（準備中、設定済み、失敗）が変わったことはイベントで更新する。
 * イベントが欠けたら読み直す。操作（置く、外す、続ける）のあとと、読んでいるゴールを替えたあとも
 * 読み直す。操作に失敗したときの文は actionError に出す。
 */
export function useBreakpoints() {
  const { breakpoints } = useApi();
  const [list, setList] = useState<BreakpointList>({ state: "loading" });
  const [stops, dispatch] = useReducer(reduceStops, new Map() as Stops);
  const { changes } = useCurrentGoal();
  const [tick, setTick] = useState(0);
  const reload = useCallback(() => setTick((t) => t + 1), []);

  useEffect(() => {
    const controller = new AbortController();
    breakpoints.listBreakpoints({}, { signal: controller.signal }).then(
      (res) => {
        if (!controller.signal.aborted) {
          setList({ state: "loaded", breakpoints: res.breakpoints });
          dispatch({ type: "loaded", stops: res.stops });
        }
      },
      (err: unknown) => {
        if (!controller.signal.aborted) {
          setList({ state: "failed", failure: describeBreakpointError("ブレークポイントの一覧の取得", err) });
        }
      },
    );
    return () => controller.abort();
  }, [breakpoints, tick, changes]);

  useEvents("breakpoint-stopped", (stop) => dispatch({ type: "stopped", stop }));
  useEvents("breakpoint-continued", (e) => dispatch({ type: "continued", component: e.component }));
  useEvents("breakpoint-changed", (changed) =>
    setList((l) => (l.state === "loaded" ? { ...l, breakpoints: applyChangedBreakpoint(l.breakpoints, changed) } : l)),
  );
  useDropped(reload);

  const { error: actionError, act } = useAction(describeBreakpointFailure, reload);
  /** 操作を行い、成否にかかわらず読み直す。失敗したら action の文を actionError に出す。成否を返す。 */
  const run = (action: string, call: () => Promise<unknown>) => act(action, call).then((r) => r.ok);

  return {
    list,
    stops,
    actionError,
    set: (component: string, location: BreakpointLocation) =>
      run("ブレークポイントを置くこと", () => breakpoints.setBreakpoint({ component, location })),
    clear: (id: string) => run(`ブレークポイント ${id} を外すこと`, () => breakpoints.clearBreakpoint({ id })),
    resume: (component: string) =>
      run(`${component} の続きの実行`, () => breakpoints.continueBreakpoint({ component })),
  };
}
