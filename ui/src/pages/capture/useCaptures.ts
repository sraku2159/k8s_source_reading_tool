import { useCallback, useMemo } from "react";
import { useApi } from "../../api/ApiProvider";
import { type Loadable, useAction, useReloadable } from "../../api/loadable";
import type { Capture } from "../../gen/ui/v1/ui_pb";
import { type DumpReader, loadedValue } from "../dump/dumpReader";
import { describeCaptureError } from "./captures";

/** 関数の入口で取ったスナップショットの一覧の状態。並びはバックエンドのまま（取った時刻の古いものから）。 */
export type CaptureList = Loadable<{ captures: Capture[] }>;

const listFailure = (err: unknown) => describeCaptureError("関数の入口で取ったスナップショットの一覧の取得", err);

/**
 * 関数の入口で取ったスナップショットの目録を ListCaptures で読む。reload で読み直し、remove で DeleteCapture を
 * 呼んで読み直す。removeError は最後に消せなかったときの文。
 */
export function useCaptures() {
  const { captures } = useApi();
  const fetch = useCallback(
    (signal: AbortSignal) => captures.listCaptures({}, { signal }).then((res) => ({ captures: res.captures })),
    [captures],
  );
  const { value: list, reload } = useReloadable(fetch, listFailure);
  const { error: removeError, act } = useAction(describeCaptureError, reload);
  const remove = (id: string) => {
    void act(`スナップショット ${id} の削除`, () => captures.deleteCapture({ id }));
  };
  return { list, reload, remove, removeError };
}

/** 関数の入口で取ったスナップショット captureId を、CaptureService で読む DumpReader。 */
export function useCaptureDumpReader(captureId: string, component: string): DumpReader {
  const { captures } = useApi();
  return useMemo(
    () => ({
      key: captureId,
      component,
      goroutines: (signal) => captures.listCaptureGoroutines({ captureId }, { signal }).then((res) => res.goroutines),
      stack: (goroutine, signal) =>
        captures
          .getCaptureStack({ captureId, goroutine }, { signal })
          .then((res) => ({ frames: res.frames, values: res.values })),
      loadValue: (ref) => loadedValue(captures.loadCaptureValue({ captureId, ref }), describeCaptureError),
      describeError: describeCaptureError,
    }),
    [captures, captureId, component],
  );
}
