import { useEffect, useState } from "react";
import { useApi } from "../../api/ApiProvider";
import type { SourceDirEntry } from "../../gen/ui/v1/ui_pb";
import { describeSourceError } from "../source/source";

export type SourceDirState =
  { state: "loading" } | { state: "failed"; message: string } | { state: "loaded"; entries: SourceDirEntry[] };

/** component を最後にビルドした参照先の dir の中身を読む。dir を変えるときは、呼ぶ部品を key で作り直す。 */
export function useSourceDir(component: string, dir: string): SourceDirState {
  const { sources } = useApi();
  const [state, setState] = useState<SourceDirState>({ state: "loading" });
  useEffect(() => {
    const controller = new AbortController();
    sources.listSourceDir({ component, dir }, { signal: controller.signal }).then(
      ({ entries }) => {
        if (!controller.signal.aborted) {
          setState({ state: "loaded", entries });
        }
      },
      (err: unknown) => {
        if (!controller.signal.aborted) {
          setState({ state: "failed", message: describeSourceError("ディレクトリの読み込み", err) });
        }
      },
    );
    return () => controller.abort();
  }, [sources, component, dir]);
  return state;
}
