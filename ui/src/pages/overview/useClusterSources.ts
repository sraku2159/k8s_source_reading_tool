import { useCallback } from "react";
import { useApi, useEvents } from "../../api/ApiProvider";
import { errorText } from "../../api/failure";
import { useReloadable } from "../../api/loadable";
import type { ComponentSource } from "../../gen/ui/v1/ui_pb";

const none: readonly ComponentSource[] = [];

/** コンポーネントごとの、最後に成功したビルドの参照先。起動の手順が終わるたびに読み直す。読めるまでは空。 */
export function useClusterSources(): readonly ComponentSource[] {
  const { cluster } = useApi();
  const fetch = useCallback(
    (signal: AbortSignal) => cluster.listSources({}, { signal }).then((res) => ({ sources: res.sources })),
    [cluster],
  );
  const { value, reload } = useReloadable(fetch, errorText);
  useEvents("cluster-progress", (p) => {
    if (p.status === "succeeded" || p.status === "failed") {
      reload();
    }
  });
  return value.state === "loaded" ? value.sources : none;
}
