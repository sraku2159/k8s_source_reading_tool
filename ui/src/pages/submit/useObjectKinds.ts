import { useCallback } from "react";
import { useApi } from "../../api/ApiProvider";
import { type Loadable, useReloadable } from "../../api/loadable";
import type { ObjectKind } from "../../gen/ui/v1/ui_pb";
import { describeFailure, sortKinds } from "./submit";

/** 送信できる種類の一覧を読んだ結果。 */
export type KindList = Loadable<{ kinds: ObjectKind[] }>;

const failure = (err: unknown) => describeFailure("種類の一覧の取得", err);

/** 送信できる種類（CRD を含む）を、ListKinds で表示名の順に読む。 */
export function useObjectKinds(): KindList {
  const { objects } = useApi();
  const fetch = useCallback(
    (signal: AbortSignal) => objects.listKinds({}, { signal }).then((res) => ({ kinds: sortKinds(res.kinds) })),
    [objects],
  );
  return useReloadable(fetch, failure).value;
}
