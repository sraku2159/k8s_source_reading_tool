import { useCallback, useEffect, useState } from "react";
import { useApi } from "../../api/ApiProvider";
import { describeReadFailure, describeStartFailure, toMeasurementStatus, type MeasurementStatus } from "./overhead";
import type { FailureNotice } from "../../api/failure";

export interface UseOverheadMeasurementOptions {
  /** 測っている途中に読み直す間隔（ミリ秒）。終わりを知らせるイベントがないので、間隔を置いて読む。 */
  intervalMs?: number;
}

/**
 * 追跡のオーバーヘッドの測定の状態を GetOverheadMeasurement で読む。開いたときに1回読み、測っている途中のあいだは
 * 間隔を置いて読み直す。start は MeasureOverhead で測り始めて、すぐ読み直す。
 * 読めなかったときは unknown にし、測っている途中だったかは分からないので読み直さない（refresh で読み直す）。
 */
export function useOverheadMeasurement({ intervalMs = 2000 }: UseOverheadMeasurementOptions = {}) {
  const { traces } = useApi();
  const [status, setStatus] = useState<MeasurementStatus>({ state: "unknown" });
  const [starting, setStarting] = useState(false);
  const [startError, setStartError] = useState<FailureNotice>();
  const [tick, setTick] = useState(0);

  const read = useCallback(
    (signal: AbortSignal): Promise<MeasurementStatus> =>
      traces.getOverheadMeasurement({}, { signal }).then(toMeasurementStatus, (err: unknown) => ({
        state: "unknown" as const,
        failure: describeReadFailure(err),
      })),
    [traces],
  );

  useEffect(() => {
    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout> | undefined;
    const loop = () => {
      void read(controller.signal).then((next) => {
        if (controller.signal.aborted) {
          return;
        }
        setStatus(next);
        if (next.state === "running") {
          timer = setTimeout(loop, intervalMs);
        }
      });
    };
    loop();
    return () => {
      controller.abort();
      clearTimeout(timer);
    };
  }, [intervalMs, read, tick]);

  const refresh = () => setTick((t) => t + 1);
  const start = (manifest: string, runs: number) => {
    setStarting(true);
    setStartError(undefined);
    traces.measureOverhead({ manifest, runs }).then(
      () => {
        setStarting(false);
        refresh();
      },
      (err: unknown) => {
        setStarting(false);
        setStartError(describeStartFailure(err));
        refresh();
      },
    );
  };
  return { status, starting, startError, start, refresh };
}
