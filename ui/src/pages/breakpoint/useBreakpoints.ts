import { useCallback, useEffect, useReducer, useState } from "react";
import { useApi, useDropped, useEvents } from "../../api/ApiProvider";
import { useAction } from "../../api/loadable";
import type { BreakpointLocation } from "../../gen/ui/v1/ui_pb";
import { useCurrentGoal } from "../goal/CurrentGoal";
import {
  describeBreakpointError,
  describeBreakpointFailure,
  initialBreakpoints,
  reduceBreakpoints,
} from "./breakpoints";

/**
 * ブレークポイントの一覧と、止まっているコンポーネント。開いたときに ListBreakpoints で読み、止まったことと
 * 続きを実行し始めたこと、ブレークポイントの状態（準備中、設定済み、失敗）が変わったことはイベントで更新する（reduceBreakpoints）。
 * イベントが欠けたら読み直す。操作（置く、外す、続ける）のあとと、読んでいるゴールを替えたあとも
 * 読み直す。操作に失敗したときの文は actionError に出す。
 */
export function useBreakpoints() {
  const { breakpoints } = useApi();
  const [{ list, stops }, dispatch] = useReducer(reduceBreakpoints, initialBreakpoints);
  const { changes } = useCurrentGoal();
  const [tick, setTick] = useState(0);
  const reload = useCallback(() => setTick((t) => t + 1), []);

  useEffect(() => {
    const controller = new AbortController();
    dispatch({ type: "asked" });
    breakpoints.listBreakpoints({}, { signal: controller.signal }).then(
      (res) => {
        if (!controller.signal.aborted) {
          dispatch({ type: "loaded", breakpoints: res.breakpoints, stops: res.stops });
        }
      },
      (err: unknown) => {
        if (!controller.signal.aborted) {
          dispatch({ type: "failed", failure: describeBreakpointError("ブレークポイントの一覧の取得", err) });
        }
      },
    );
    return () => controller.abort();
  }, [breakpoints, tick, changes]);

  useEvents("breakpoint-stopped", (stop) => dispatch({ type: "stopped", stop }));
  useEvents("breakpoint-continued", (e) => dispatch({ type: "continued", component: e.component }));
  useEvents("breakpoint-changed", (breakpoint) => dispatch({ type: "changed", breakpoint }));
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
