import { useCallback, useEffect, useState } from "react";
import { useApi } from "../../api/ApiProvider";
import type { DetailedFunction } from "../../gen/ui/v1/ui_pb";
import { describeDetailedError, type DepthRange } from "./detailed";

/** 詳しく記録する関数の一覧の状態。 */
export type DetailedList =
  | { state: "loading" }
  | { state: "failed"; message: string }
  | { state: "loaded"; functions: DetailedFunction[]; range: DepthRange };

/**
 * 詳しく記録する関数の一覧。開いたときに ListDetailedFunctions で読み、操作（指定、深さの変更、外す）のあとに
 * 読み直す。操作に失敗したときの文は actionError に出す。
 */
export function useDetailedFunctions() {
  const { detailed } = useApi();
  const [list, setList] = useState<DetailedList>({ state: "loading" });
  const [actionError, setActionError] = useState<string>();
  const [tick, setTick] = useState(0);
  const reload = useCallback(() => setTick((t) => t + 1), []);

  useEffect(() => {
    const controller = new AbortController();
    detailed.listDetailedFunctions({}, { signal: controller.signal }).then(
      (res) => {
        if (!controller.signal.aborted) {
          setList({ state: "loaded", functions: res.functions, range: { min: res.minDepth, max: res.maxDepth } });
        }
      },
      (err: unknown) => {
        if (!controller.signal.aborted) {
          setList({ state: "failed", message: describeDetailedError("詳しく記録する関数の一覧の取得", err) });
        }
      },
    );
    return () => controller.abort();
  }, [detailed, tick]);

  /** 操作 run を行い、成否にかかわらず読み直す。失敗したら action の文を actionError に出す。成否を返す。 */
  const act = (action: string, run: () => Promise<unknown>): Promise<boolean> => {
    setActionError(undefined);
    return run().then(
      () => {
        reload();
        return true;
      },
      (err: unknown) => {
        setActionError(describeDetailedError(action, err));
        reload();
        return false;
      },
    );
  };

  return {
    list,
    actionError,
    set: (component: string, fn: string, depth: number) =>
      act("関数の指定", () => detailed.setDetailedFunction({ function: { component, function: fn, depth } })),
    remove: (component: string, fn: string) =>
      act("関数の指定の解除", () => detailed.removeDetailedFunction({ component, function: fn })),
  };
}
