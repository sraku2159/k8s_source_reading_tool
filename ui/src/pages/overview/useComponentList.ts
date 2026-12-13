import { useEffect, useState } from "react";
import { useApi } from "../../api/ApiProvider";
import type { Component } from "../../gen/ui/v1/ui_pb";

/** 全体図に描くコンポーネントの一覧を読んだ結果。 */
export type ComponentList =
  { kind: "loading" } | { kind: "error"; message: string } | { kind: "loaded"; components: Component[] };

/** 全体図に描くコンポーネントとそのつながりを、ListComponents で一度だけ読む（定義はクラスタの起動で変わらない）。 */
export function useComponentList(): ComponentList {
  const { cluster } = useApi();
  const [list, setList] = useState<ComponentList>({ kind: "loading" });
  useEffect(() => {
    const controller = new AbortController();
    cluster.listComponents({}, { signal: controller.signal }).then(
      (res) => setList({ kind: "loaded", components: res.components }),
      (err: unknown) => {
        if (!controller.signal.aborted) {
          setList({ kind: "error", message: err instanceof Error ? err.message : String(err) });
        }
      },
    );
    return () => controller.abort();
  }, [cluster]);
  return list;
}
