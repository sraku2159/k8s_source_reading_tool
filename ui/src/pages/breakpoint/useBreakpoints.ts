import { useCallback, useEffect, useReducer, useState } from "react";
import { useApi, useDropped, useEvents } from "../../api/ApiProvider";
import type { Breakpoint, BreakpointLocation } from "../../gen/ui/v1/ui_pb";
import { describeBreakpointError, reduceStops, type Stops } from "./breakpoints";

/** 置いたブレークポイントの一覧の状態。 */
export type BreakpointList =
  { state: "loading" } | { state: "failed"; message: string } | { state: "loaded"; breakpoints: Breakpoint[] };

/**
 * ブレークポイントの一覧と、止まっているコンポーネント。開いたときに ListBreakpoints で読み、止まったことと
 * 続きを実行し始めたことはイベントで更新する。イベントが欠けたら読み直す。操作（置く、外す、続ける）のあとも
 * 読み直す。操作に失敗したときの文は actionError に出す。
 */
export function useBreakpoints() {
  const { breakpoints } = useApi();
  const [list, setList] = useState<BreakpointList>({ state: "loading" });
  const [stops, dispatch] = useReducer(reduceStops, new Map() as Stops);
  const [actionError, setActionError] = useState<string>();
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
          setList({ state: "failed", message: describeBreakpointError("ブレークポイントの一覧の取得", err) });
        }
      },
    );
    return () => controller.abort();
  }, [breakpoints, tick]);

  useEvents("breakpoint-stopped", (stop) => dispatch({ type: "stopped", stop }));
  useEvents("breakpoint-continued", (e) => dispatch({ type: "continued", component: e.component }));
  useDropped(reload);

  /** 操作 run を行い、成功したら読み直す。失敗したら action の文を actionError に出す。成否を返す。 */
  const act = (action: string, run: () => Promise<unknown>): Promise<boolean> => {
    setActionError(undefined);
    return run().then(
      () => {
        reload();
        return true;
      },
      (err: unknown) => {
        setActionError(describeBreakpointError(action, err));
        reload();
        return false;
      },
    );
  };

  return {
    list,
    stops,
    actionError,
    set: (component: string, location: BreakpointLocation) =>
      act("ブレークポイントを置くこと", () => breakpoints.setBreakpoint({ component, location })),
    clear: (id: string) => act(`ブレークポイント ${id} を外すこと`, () => breakpoints.clearBreakpoint({ id })),
    resume: (component: string) =>
      act(`${component} の続きの実行`, () => breakpoints.continueBreakpoint({ component })),
  };
}
