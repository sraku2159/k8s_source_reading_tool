import { useCallback } from "react";
import { useApi, useDropped, useEvents } from "../../api/ApiProvider";
import { errorText } from "../../api/failure";
import { useReloadable, type Loadable } from "../../api/loadable";
import { LaunchMode, type ComponentSource, type RestoreProblem } from "../../gen/ui/v1/ui_pb";
import { kubernetesSource } from "./kubernetesVersion";

/**
 * 参照先を読んだ結果。sources はコンポーネントごとの、最後に成功したビルドの参照先（まだなければ空）、lastStarted は、最後の
 * 起動の参照先（バックエンドを作り直したあとも残る。まだ一度も起動していなければ空）、lastLaunchMode は、そのときの
 * 起動オプションの渡し方、defaultVersion は、指定しなければ使う
 * Kubernetes のバージョン（分からなければ空）、notRestored は、バックエンドを起動し直したあとに読み戻せなかったもの。
 */
export type ClusterSources = Loadable<{
  sources: readonly ComponentSource[];
  lastStarted: readonly ComponentSource[];
  lastLaunchMode: LaunchMode;
  defaultVersion: string;
  notRestored: readonly RestoreProblem[];
}>;

/** 参照先を読めたときの結果。 */
export type LoadedClusterSources = Extract<ClusterSources, { state: "loaded" }>;

/** 参照先を読む。起動の手順が終わるたびと、イベントが欠けたとき（バックエンドが起動し直したときも含む）に読み直す。 */
export function useClusterSources(): ClusterSources {
  const { cluster } = useApi();
  const fetch = useCallback(
    (signal: AbortSignal) =>
      cluster.listSources({}, { signal }).then((res) => ({
        sources: res.sources,
        lastStarted: res.lastStarted,
        lastLaunchMode: res.lastLaunchMode,
        defaultVersion: res.defaults[kubernetesSource]?.ref ?? "",
        notRestored: res.notRestored,
      })),
    [cluster],
  );
  const { value, reload } = useReloadable(fetch, errorText);
  useEvents("cluster-progress", (p) => {
    if (p.status === "succeeded" || p.status === "failed") {
      reload();
    }
  });
  useDropped(reload);
  return value;
}
