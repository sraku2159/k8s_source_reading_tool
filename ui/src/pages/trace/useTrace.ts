import { useCallback, useEffect, useReducer } from "react";
import { useApi, useDropped, useEvents } from "../../api/ApiProvider";
import { initialTraceState, traceReducer, type TraceState } from "./traceState";
import { describeTraceError } from "./traceView";

/**
 * トレース traceId を GetTrace で読み、記録の途中に trace-step のイベントで加わるステップを足していく。
 * イベントが欠けたときと reload を呼んだときは、GetTrace で取り直す。
 */
export function useTrace(traceId: string): { trace: TraceState; reload: () => void } {
  const { traces } = useApi();
  const [trace, dispatch] = useReducer(traceReducer, initialTraceState);

  const fetchTrace = useCallback(
    (signal?: AbortSignal) =>
      traces.getTrace({ id: traceId }, { signal }).then(
        (res) => {
          if (signal?.aborted) {
            return;
          }
          dispatch(
            res.trace
              ? { type: "fetched", trace: res.trace }
              : { type: "fetchFailed", message: `トレース ${traceId} の応答が空でした` },
          );
        },
        (err: unknown) => {
          if (!signal?.aborted) {
            dispatch({ type: "fetchFailed", message: describeTraceError("トレースの取得", err) });
          }
        },
      ),
    [traces, traceId],
  );

  useEffect(() => {
    const controller = new AbortController();
    void fetchTrace(controller.signal);
    return () => controller.abort();
  }, [fetchTrace]);
  useEvents("trace-step", (data) => {
    if (data.traceId === traceId && data.step) {
      dispatch({ type: "stepAdded", step: data.step });
    }
  });
  useDropped(() => void fetchTrace());
  return { trace, reload: () => void fetchTrace() };
}
