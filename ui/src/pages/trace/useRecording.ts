import { Code, ConnectError } from "@connectrpc/connect";
import { useCallback, useEffect, useState } from "react";
import { useApi } from "../../api/ApiProvider";

/** 記録の API の失敗の文。 */
function describeRecordingError(action: string, err: unknown): string {
  const e = ConnectError.from(err);
  return `${action}に失敗しました（${Code[e.code]}）: ${e.rawMessage}`;
}

/** 記録の状態。unknown は、まだ読んでいないか、読めなかったこと。 */
export type RecordingStatus =
  { state: "unknown"; message?: string } | { state: "idle" } | { state: "recording"; traceId: string };

/** GetRecording の応答を、記録の状態に直す。 */
export function toRecordingStatus(res: { recording: boolean; traceId: string }): RecordingStatus {
  return res.recording ? { state: "recording", traceId: res.traceId } : { state: "idle" };
}

/** トレース traceId の記録が終わったか。記録の状態が分からないうちは、終わったとみなさない。 */
export function recordingEnded(traceId: string, status: RecordingStatus): boolean {
  switch (status.state) {
    case "unknown":
      return false;
    case "idle":
      return true;
    case "recording":
      return status.traceId !== traceId;
  }
}

export interface UseRecordingOptions {
  /** 読むか。false のあいだは読まない。 */
  active?: boolean;
  /** 読み直す間隔（ミリ秒）。記録の終わりを知らせるイベントがないので、間隔を置いて GetRecording で読む。 */
  intervalMs?: number;
}

/**
 * 記録の途中かどうかを、GetRecording で間隔を置いて読む。refresh はすぐ読み直し、stop は記録を止めて
 * （StopRecording）読み直す。
 * 読めなかったときは unknown にし、読み直しは続ける（古いバックエンドでも、送信を止めたままにしないため）。
 */
export function useRecording({ active = true, intervalMs = 2000 }: UseRecordingOptions = {}) {
  const { traces } = useApi();
  const [status, setStatus] = useState<RecordingStatus>({ state: "unknown" });
  const [stopError, setStopError] = useState<string>();
  const [tick, setTick] = useState(0);

  const read = useCallback(
    (signal: AbortSignal) =>
      traces.getRecording({}, { signal }).then(
        (res) => {
          if (!signal.aborted) {
            setStatus(toRecordingStatus(res));
          }
        },
        (err: unknown) => {
          if (!signal.aborted) {
            setStatus({ state: "unknown", message: describeRecordingError("記録の状態の取得", err) });
          }
        },
      ),
    [traces],
  );

  useEffect(() => {
    if (!active) {
      return;
    }
    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout> | undefined;
    const loop = () => {
      void read(controller.signal).then(() => {
        if (!controller.signal.aborted) {
          timer = setTimeout(loop, intervalMs);
        }
      });
    };
    loop();
    return () => {
      controller.abort();
      clearTimeout(timer);
    };
  }, [active, intervalMs, read, tick]);

  const stop = () => {
    setStopError(undefined);
    traces.stopRecording({}).then(
      () => setTick((t) => t + 1),
      (err: unknown) => {
        // 止める前に記録が終わっていたとき（not_found）は、止まっているので失敗とはしない。
        if (ConnectError.from(err).code !== Code.NotFound) {
          setStopError(describeRecordingError("記録の停止", err));
        }
        setTick((t) => t + 1);
      },
    );
  };
  const refresh = () => setTick((t) => t + 1);
  return { status, refresh, stop, stopError };
}
