import { useCallback } from "react";
import { useApi } from "../../api/ApiProvider";
import { readNotice } from "../../api/failure";
import { type Loadable, useReloadable } from "../../api/loadable";
import type { Component } from "../../gen/ui/v1/ui_pb";

const readFailure = (err: unknown) => readNotice("コンポーネントの一覧", err);

/** 全体図に描くコンポーネントの一覧を読んだ結果。 */
export type ComponentList = Loadable<{ components: Component[] }>;

/** 全体図に描くコンポーネントとそのつながりを、ListComponents で一度だけ読む（定義はクラスタの起動で変わらない）。 */
export function useComponentList(): ComponentList {
  const { cluster } = useApi();
  const fetch = useCallback(
    (signal: AbortSignal) => cluster.listComponents({}, { signal }).then((res) => ({ components: res.components })),
    [cluster],
  );
  return useReloadable(fetch, readFailure).value;
}
