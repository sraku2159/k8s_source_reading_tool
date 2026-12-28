import { useCallback } from "react";
import { useApi } from "../../api/ApiProvider";
import { type Loadable, useReloadable } from "../../api/loadable";
import type { CaptureSpaceComponent, CaptureSpaceFunction, Unreadable } from "../../gen/ui/v1/ui_pb";
import { describeCaptureError } from "./captures";

/** 次の記録で要るスナップショットの量の見積もりの状態。unreadable は、読めないゴールとトレース。あれば、何も消さない。 */
export type CaptureSpace = Loadable<{
  components: CaptureSpaceComponent[];
  functions: CaptureSpaceFunction[];
  unreadable: Unreadable[];
}>;

const failure = (err: unknown) => describeCaptureError("スナップショットの空きの見積もり", err);

/**
 * 次の記録で要るスナップショットの量を EstimateCaptureSpace で見積もる（docs/decisions/0033-capture-space.md）。goalId があれば、
 * 回数の平均をそのゴールの記録だけで数える。reload で読み直す（送信のあとなど）。
 */
export function useCaptureSpace(goalId = ""): { space: CaptureSpace; reload: () => void } {
  const { captures } = useApi();
  const fetch = useCallback(
    (signal: AbortSignal) =>
      captures
        .estimateCaptureSpace({ goalId }, { signal })
        .then((res) => ({ components: res.components, functions: res.functions, unreadable: res.unreadable })),
    [captures, goalId],
  );
  const { value, reload } = useReloadable(fetch, failure);
  return { space: value, reload };
}
