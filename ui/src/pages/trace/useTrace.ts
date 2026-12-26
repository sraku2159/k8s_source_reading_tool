import { useCallback, useEffect, useReducer } from "react";
import { useApi, useDropped, useEvents } from "../../api/ApiProvider";
import { initialTraceState, traceReducer, type TraceState } from "./traceState";
import { describeTraceError } from "./traceView";
import { plainNotice } from "../../api/failure";

/**
 * トレース traceId を GetTrace で読み、記録の途中に trace-step と trace-loss のイベントで加わるステップと捨てた数の
 * 知らせを足していく。
 * イベントが欠けたときと reload を呼んだときは、GetTrace で取り直す。送信したデータに関係しない処理のステップも
 * 含めて読み（include_unrelated）、出すかどうかは表示の側（buildTraceView）で切り替える。そうすると、切り替えのたびに
 * 取り直さずに済み、隠したステップの数も出せる。
 */
export function useTrace(traceId: string): { trace: TraceState; reload: () => void } {
  const { traces } = useApi();
  const [trace, dispatch] = useReducer(traceReducer, initialTraceState);

  const fetchTrace = useCallback(
    (signal?: AbortSignal) =>
      traces.getTrace({ id: traceId, includeUnrelated: true }, { signal }).then(
        (res) => {
          if (signal?.aborted) {
            return;
          }
          dispatch(
            res.trace
              ? { type: "fetched", trace: res.trace }
              : { type: "fetchFailed", failure: plainNotice(`トレース ${traceId} の応答が空でした。`) },
          );
        },
        (err: unknown) => {
          if (!signal?.aborted) {
            dispatch({ type: "fetchFailed", failure: describeTraceError("トレースの取得", err) });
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
  useEvents("trace-loss", (data) => {
    if (data.traceId === traceId && data.loss) {
      dispatch({ type: "lossAdded", loss: data.loss });
    }
  });
  useDropped(() => void fetchTrace());
  return { trace, reload: () => void fetchTrace() };
}
