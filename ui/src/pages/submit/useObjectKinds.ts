import { useEffect, useState } from "react";
import { useApi } from "../../api/ApiProvider";
import type { ObjectKind } from "../../gen/ui/v1/ui_pb";
import { describeFailure, sortKinds } from "./submit";

/** 送信できる種類の一覧を読んだ結果。 */
export type KindList =
  { kind: "loading" } | { kind: "error"; message: string } | { kind: "loaded"; kinds: ObjectKind[] };

/** 送信できる種類（CRD を含む）を、ListKinds で表示名の順に読む。 */
export function useObjectKinds(): KindList {
  const { objects } = useApi();
  const [list, setList] = useState<KindList>({ kind: "loading" });
  useEffect(() => {
    const controller = new AbortController();
    objects.listKinds({}, { signal: controller.signal }).then(
      (res) => setList({ kind: "loaded", kinds: sortKinds(res.kinds) }),
      (err: unknown) => {
        if (!controller.signal.aborted) {
          setList({ kind: "error", message: describeFailure("種類の一覧の取得", err) });
        }
      },
    );
    return () => controller.abort();
  }, [objects]);
  return list;
}
