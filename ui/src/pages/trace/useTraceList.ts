import { useCallback, useEffect, useRef } from "react";
import { useApi, useDropped, useEvents } from "../../api/ApiProvider";
import { type Loadable, useReloadable } from "../../api/loadable";
import type { TraceSummary, Unreadable } from "../../gen/ui/v1/ui_pb";
import { sortNewestFirst } from "./traceList";
import { describeTraceError } from "./traceView";
import { recordingEnded, toRecordingStatus, useRecording, type RecordingStatus } from "./useRecording";

/**
 * トレースの一覧の状態。unreadable は、一覧に入っていない読めないトレース。left は、記録は終わったのに、結果を保存し終えていない
 * トレースの ID。
 */
export type TraceList = Loadable<{ traces: TraceSummary[]; unreadable: Unreadable[]; left: ReadonlySet<string> }>;

/** 一覧を出す前に、記録の状態を待つ上限。過ぎたら分からないものとして一覧を出し、useRecording が読んだときに取り直す。 */
const recordingStatusTimeoutMs = 2_000;

const failure = (err: unknown) => describeTraceError("トレースの一覧の取得", err);

/**
 * 保存したトレースの要約を、送信した時刻の新しいものから順に返す。reload で取り直す（取り直すあいだは前の一覧を出したままにする）。
 * 知らないトレースのステップが届いたとき（新しく記録が始まったとき）と、イベントが欠けたときに取り直す。
 * 記録中のトレースの記録が終わったときも取り直す。
 * 知らないトレースで取り直すのは、トレースごとに1回にする（一覧に出ないトレースのステップが続けて届いても、そのたびに
 * 取り直さないため）。
 */
export function useTraceList(): { list: TraceList; reload: () => void } {
  const { traces } = useApi();
  const asked = useRef(new Set<string>());
  const fetch = useCallback(
    async (signal: AbortSignal) => {
      // 記録の状態を先に読む。バックエンドは保存を終えてから記録が終わったと答えるので、終わったあとに読んだ一覧でも終わっていない
      // ものは、保存し終えていない。
      // 記録を始めている途中のバックエンドは、始め終えるまで答えないので、待つ上限を付けて一覧を出す。
      const status = await traces
        .getRecording({}, { signal, timeoutMs: recordingStatusTimeoutMs })
        .then(toRecordingStatus, (): RecordingStatus => ({
          state: "unknown",
        }));
      const res = await traces.listTraces({}, { signal });
      const left = res.traces.filter((t) => !t.finished && recordingEnded(t.id, status)).map((t) => t.id);
      return { traces: sortNewestFirst(res.traces), unreadable: res.unreadable, left: new Set(left) };
    },
    [traces],
  );
  const { value: list, reload } = useReloadable(fetch, failure);
  // 一覧に終わっていないものがあるあいだ、記録の状態を読み、記録中か保存し終えていないかが一覧と違ってきたら、取り直す。
  const unfinished = list.state === "loaded" ? list.traces.filter((t) => !t.finished) : [];
  const { status } = useRecording({ active: unfinished.length > 0 });
  const stale =
    list.state === "loaded" &&
    status.state !== "unknown" &&
    unfinished.some((t) => recordingEnded(t.id, status) !== list.left.has(t.id));
  useEffect(() => {
    if (stale) {
      reload();
    }
  }, [stale, reload]);

  useEvents("trace-step", (data) => {
    const known = list.state === "loaded" && list.traces.some((t) => t.id === data.traceId);
    if (list.state === "loaded" && !known && !asked.current.has(data.traceId)) {
      asked.current.add(data.traceId);
      reload();
    }
  });
  useDropped(reload);
  return { list, reload };
}
