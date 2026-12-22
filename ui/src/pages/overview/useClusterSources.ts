import { useCallback } from "react";
import { useApi, useEvents } from "../../api/ApiProvider";
import { errorText } from "../../api/failure";
import { useReloadable, type Loadable } from "../../api/loadable";
import type { ComponentSource } from "../../gen/ui/v1/ui_pb";
import { kubernetesSource } from "./kubernetesVersion";

/**
 * 参照先を読んだ結果。sources はコンポーネントごとの、最後に成功したビルドの参照先（まだなければ空）、defaultVersion は、指定
 * しなければ使う Kubernetes のバージョン（分からなければ空）。
 */
export type ClusterSources = Loadable<{ sources: readonly ComponentSource[]; defaultVersion: string }>;

/** 参照先を読む。起動の手順が終わるたびに読み直す。 */
export function useClusterSources(): ClusterSources {
  const { cluster } = useApi();
  const fetch = useCallback(
    (signal: AbortSignal) =>
      cluster.listSources({}, { signal }).then((res) => ({
        sources: res.sources,
        defaultVersion: res.defaults[kubernetesSource]?.ref ?? "",
      })),
    [cluster],
  );
  const { value, reload } = useReloadable(fetch, errorText);
  useEvents("cluster-progress", (p) => {
    if (p.status === "succeeded" || p.status === "failed") {
      reload();
    }
  });
  return value;
}
