import { useCallback } from "react";
import { useApi } from "../../api/ApiProvider";
import { readNotice } from "../../api/failure";
import { type Loadable, useReloadable } from "../../api/loadable";
import { useStepsEnded } from "../../cluster/useStepsEnded";
import type { ComponentSource, PreparedSource } from "../../gen/ui/v1/ui_pb";

const readFailure = (err: unknown) => readNotice("参照先", err);

/** コンポーネントの参照先を読んだ結果。まだビルドしていなければ source を持たない。 */
export type ComponentSourceState = Loadable<{ source?: PreparedSource }>;

/** sources の中から component のソースを選ぶ。 */
export function pickSource(sources: readonly ComponentSource[], component: string): PreparedSource | undefined {
  return sources.find((s) => s.component === component)?.source;
}

/**
 * component の参照先を ListSources で読む。起動の手順が終わるたびと、イベントが欠けたときに取り直す（起動し直すと参照先が
 * 変わるため）。
 */
export function useComponentSource(component: string): ComponentSourceState {
  const { cluster } = useApi();
  const fetch = useCallback(
    (signal: AbortSignal) =>
      cluster.listSources({}, { signal }).then((res) => ({ source: pickSource(res.sources, component) })),
    [cluster, component],
  );
  const { value, reload } = useReloadable(fetch, readFailure);
  useStepsEnded(reload);
  return value;
}
