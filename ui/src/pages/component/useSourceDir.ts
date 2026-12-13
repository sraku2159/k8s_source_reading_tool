import { useCallback } from "react";
import { type Loadable, useFetched } from "../../api/loadable";
import { useApi } from "../../api/ApiProvider";
import type { SourceDirEntry } from "../../gen/ui/v1/ui_pb";
import { describeSourceError } from "../source/source";

export type SourceDirState = Loadable<{ entries: SourceDirEntry[] }>;

const failure = (err: unknown) => describeSourceError("ディレクトリの読み込み", err);

/** component を最後にビルドした参照先の dir の中身を読む。 */
export function useSourceDir(component: string, dir: string): SourceDirState {
  const { sources } = useApi();
  const fetch = useCallback(
    (signal: AbortSignal) => sources.listSourceDir({ component, dir }, { signal }).then(({ entries }) => ({ entries })),
    [sources, component, dir],
  );
  return useFetched(`${component}\n${dir}`, fetch, failure);
}
