import { useCallback, useEffect, useRef, useState } from "react";
import { useApi, useDropped, useEvents } from "../../api/ApiProvider";
import type { TraceSummary } from "../../gen/ui/v1/ui_pb";
import { sortNewestFirst } from "./traceList";
import { describeTraceError } from "./traceView";

/** トレースの一覧の状態。 */
export type TraceList =
  { state: "loading" } | { state: "failed"; message: string } | { state: "loaded"; traces: TraceSummary[] };

/**
 * 保存したトレースの要約を、送信した時刻の新しいものから順に返す。kind が空でなければ、その種類で絞る。
 * 知らないトレースのステップが届いたとき（新しく記録が始まったとき）と、イベントが欠けたときに取り直す。
 * 知らないトレースで取り直すのは、トレースごとに1回にする（絞った種類と違うトレースのステップが続けて届いても、
 * そのたびに取り直さないため）。
 */
export function useTraceList(kind: string): TraceList {
  const { traces } = useApi();
  const [list, setList] = useState<TraceList>({ state: "loading" });
  const asked = useRef(new Set<string>());

  const fetchList = useCallback(
    (signal?: AbortSignal) =>
      traces.listTraces({ kind }, { signal }).then(
        (res) => {
          if (!signal?.aborted) {
            setList({ state: "loaded", traces: sortNewestFirst(res.traces) });
          }
        },
        (err: unknown) => {
          if (!signal?.aborted) {
            setList({ state: "failed", message: describeTraceError("トレースの一覧の取得", err) });
          }
        },
      ),
    [traces, kind],
  );

  useEffect(() => {
    const controller = new AbortController();
    void fetchList(controller.signal);
    return () => controller.abort();
  }, [fetchList]);
  useEvents("trace-step", (data) => {
    const known = list.state === "loaded" && list.traces.some((t) => t.id === data.traceId);
    if (list.state === "loaded" && !known && !asked.current.has(data.traceId)) {
      asked.current.add(data.traceId);
      void fetchList();
    }
  });
  useDropped(() => void fetchList());
  return list;
}
