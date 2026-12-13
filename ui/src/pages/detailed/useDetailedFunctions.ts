import { useCallback } from "react";
import { useApi } from "../../api/ApiProvider";
import { useAction, useReloadable, type Loadable } from "../../api/reloadable";
import type { DetailedFunction } from "../../gen/ui/v1/ui_pb";
import { describeDetailedError, type DepthRange } from "./detailed";

/** 詳しく記録する関数の一覧の状態。 */
export type DetailedList = Loadable<{ functions: DetailedFunction[]; range: DepthRange }>;

const listFailure = (err: unknown) => describeDetailedError("詳しく記録する関数の一覧の取得", err);

/**
 * 詳しく記録する関数の一覧。開いたときに ListDetailedFunctions で読み、操作（指定、深さの変更、外す）のあとに
 * 読み直す。操作に失敗したときの文は actionError に出す。
 */
export function useDetailedFunctions() {
  const { detailed } = useApi();
  const fetch = useCallback(
    (signal: AbortSignal) =>
      detailed
        .listDetailedFunctions({}, { signal })
        .then((res) => ({ functions: res.functions, range: { min: res.minDepth, max: res.maxDepth } })),
    [detailed],
  );
  const { value: list, reload } = useReloadable(fetch, listFailure);
  const { error: actionError, act } = useAction(describeDetailedError, reload);
  const run = (action: string, call: () => Promise<unknown>) => act(action, call).then((r) => r.ok);

  return {
    list,
    actionError,
    set: (component: string, fn: string, depth: number) =>
      run("関数の指定", () => detailed.setDetailedFunction({ function: { component, function: fn, depth } })),
    remove: (component: string, fn: string) =>
      run("関数の指定の解除", () => detailed.removeDetailedFunction({ component, function: fn })),
  };
}
