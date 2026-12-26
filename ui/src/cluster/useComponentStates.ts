import { useCallback, useEffect, useState } from "react";
import { useApi, useDropped, useEvents } from "../api/ApiProvider";
import { readNotice, type FailureNotice } from "../api/failure";
import type { ComponentState } from "../gen/ui/v1/ui_pb";
import { applyState } from "./componentState";

/** コンポーネントの状態の一覧と、読めなかったときのエラー。 */
export interface ComponentStates {
  states: ComponentState[];
  error?: FailureNotice;
}

/**
 * すべてのコンポーネントの今の状態を返し、component-state のイベントで更新する。開いたときと、
 * イベントが欠けたときに GetStatus で取り直す。
 */
export function useComponentStates(): ComponentStates {
  const { cluster } = useApi();
  const [result, setResult] = useState<ComponentStates>({ states: [] });

  const reload = useCallback(
    (signal?: AbortSignal) =>
      cluster.getStatus({}, { signal }).then(
        (res) => setResult((prev) => ({ states: res.components.reduce(applyState, prev.states) })),
        (err: unknown) => {
          if (!signal?.aborted) {
            setResult((prev) => ({ ...prev, error: readNotice("状態", err) }));
          }
        },
      ),
    [cluster],
  );

  useEffect(() => {
    const controller = new AbortController();
    void reload(controller.signal);
    return () => controller.abort();
  }, [reload]);
  useEvents("component-state", (state) => setResult((prev) => ({ ...prev, states: applyState(prev.states, state) })));
  useDropped(() => void reload());
  return result;
}
