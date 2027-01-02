import { useEffect } from "react";
import { useApi } from "../../api/ApiProvider";
import { useAction } from "../../api/loadable";
import type { BreakpointLocation } from "../../gen/ui/v1/ui_pb";
import { describeBreakpointFailure } from "./breakpoints";
import { useBreakpointsStore } from "./breakpointsStore";

/**
 * ブレークポイントの一覧と、止まっているコンポーネントと、操作（置く、外す、続ける）。一覧は Layout の1つのものを見る
 * （breakpointsStore.ts）。開いたときと、操作のあとに読み直す。操作に失敗したときの文は、操作した部品の actionError にだけ出す。
 */
export function useBreakpoints() {
  const { breakpoints } = useApi();
  const { list, stops, apply, reload } = useBreakpointsStore();
  useEffect(reload, [reload]);

  const { error: actionError, act } = useAction(describeBreakpointFailure, reload);
  /** 操作を行い、成否にかかわらず読み直す。失敗したら action の文を actionError に出す。成否を返す。 */
  const run = (action: string, call: () => Promise<unknown>) => act(action, call).then((r) => r.ok);

  return {
    list,
    stops,
    actionError,
    set: (component: string, location: BreakpointLocation, action = "ブレークポイントを置くこと") =>
      run(action, () =>
        breakpoints.setBreakpoint({ component, location }).then(({ breakpoint }) => {
          if (breakpoint) {
            apply({ type: "placed", breakpoint });
          }
        }),
      ),
    clear: (id: string, action = `ブレークポイント ${id} を外すこと`) =>
      run(action, () => breakpoints.clearBreakpoint({ id }).then(() => apply({ type: "cleared", id }))),
    resume: (component: string) =>
      run(`${component} の続きの実行`, () => breakpoints.continueBreakpoint({ component })),
  };
}
