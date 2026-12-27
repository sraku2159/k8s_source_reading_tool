import { useCallback, useRef } from "react";
import { useApi, useDropped, useEvents } from "../../api/ApiProvider";
import { type Loadable, useReloadable } from "../../api/loadable";
import type { TraceSummary, Unreadable } from "../../gen/ui/v1/ui_pb";
import { sortNewestFirst } from "./traceList";
import { describeTraceError } from "./traceView";

/** トレースの一覧の状態。unreadable は、一覧に入っていない読めないトレース。 */
export type TraceList = Loadable<{ traces: TraceSummary[]; unreadable: Unreadable[] }>;

const failure = (err: unknown) => describeTraceError("トレースの一覧の取得", err);

/**
 * 保存したトレースの要約を、送信した時刻の新しいものから順に返す。kind が空でなければ、その種類で絞る。
 * 知らないトレースのステップが届いたとき（新しく記録が始まったとき）と、イベントが欠けたときに取り直す。
 * 知らないトレースで取り直すのは、トレースごとに1回にする（絞った種類と違うトレースのステップが続けて届いても、
 * そのたびに取り直さないため）。
 */
export function useTraceList(kind: string): TraceList {
  const { traces } = useApi();
  const asked = useRef(new Set<string>());
  const fetch = useCallback(
    (signal: AbortSignal) =>
      traces
        .listTraces({ kind }, { signal })
        .then((res) => ({ traces: sortNewestFirst(res.traces), unreadable: res.unreadable })),
    [traces, kind],
  );
  const { value: list, reload } = useReloadable(fetch, failure);

  useEvents("trace-step", (data) => {
    const known = list.state === "loaded" && list.traces.some((t) => t.id === data.traceId);
    if (list.state === "loaded" && !known && !asked.current.has(data.traceId)) {
      asked.current.add(data.traceId);
      reload();
    }
  });
  useDropped(reload);
  return list;
}
