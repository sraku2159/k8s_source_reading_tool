import { createContext, use, useCallback, useEffect, useMemo, useReducer, useState } from "react";
import { useApi, useDropped, useEvents } from "../../api/ApiProvider";
import { useCurrentGoal } from "../goal/CurrentGoal";
import {
  describeBreakpointError,
  initialBreakpoints,
  reduceBreakpoints,
  type BreakpointEvent,
  type BreakpointList,
  type Stops,
} from "./breakpoints";

/** 置いたブレークポイントの一覧と止まっているコンポーネントと、その読み直し方。 */
export interface BreakpointsStore {
  list: BreakpointList;
  stops: Stops;
  /** この画面で置いた・外したことを、読み直しを待たずに入れる。 */
  apply: (event: BreakpointEvent) => void;
  reload: () => void;
}

const nothing: BreakpointsStore = {
  list: { state: "loading" },
  stops: new Map(),
  apply: () => {},
  reload: () => {},
};

/** BreakpointsProvider が渡す。 */
export const BreakpointsContext = createContext<BreakpointsStore>(nothing);

/** Layout が持つ一覧。BreakpointsProvider の外（部品だけのテストなど）では、読み込み中のまま変わらない。 */
export const useBreakpointsStore = (): BreakpointsStore => use(BreakpointsContext);

/**
 * ブレークポイントの一覧と止まっているコンポーネントを持つ。コードの行番号の左、横のパネル、止まったところの表示が同じものを
 * 見られるように、Layout が1つだけ持つ（BreakpointsProvider）。使う部品が出て reload を呼ぶまでは読まない。ListBreakpoints で
 * 読み、止まったことと続きを実行し始めたこと、ブレークポイントの状態（準備中、設定済み、失敗）が変わったことはイベントで更新する
 * （reduceBreakpoints）。イベントが欠けたときと、読んでいるゴールを替えたときは読み直す。
 */
export function useBreakpointsState(): BreakpointsStore {
  const { breakpoints } = useApi();
  const [{ list, stops }, apply] = useReducer(reduceBreakpoints, initialBreakpoints);
  const { changes } = useCurrentGoal();
  const [asked, setAsked] = useState(0);
  const reload = useCallback(() => setAsked((n) => n + 1), []);
  const used = asked > 0;

  useEffect(() => {
    if (!used) {
      return;
    }
    const controller = new AbortController();
    apply({ type: "asked" });
    breakpoints.listBreakpoints({}, { signal: controller.signal }).then(
      (res) => {
        if (!controller.signal.aborted) {
          apply({ type: "loaded", breakpoints: res.breakpoints, stops: res.stops });
        }
      },
      (err: unknown) => {
        if (!controller.signal.aborted) {
          apply({ type: "failed", failure: describeBreakpointError("ブレークポイントの一覧の取得", err) });
        }
      },
    );
    return () => controller.abort();
  }, [breakpoints, used, asked, changes]);

  useEvents("breakpoint-stopped", (stop) => apply({ type: "stopped", stop }));
  useEvents("breakpoint-continued", (e) => apply({ type: "continued", component: e.component }));
  useEvents("breakpoint-changed", (breakpoint) => apply({ type: "changed", breakpoint }));
  useDropped(() => {
    if (used) {
      reload();
    }
  });
  return useMemo(() => ({ list, stops, apply, reload }), [list, stops, reload]);
}
