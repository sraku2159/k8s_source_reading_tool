import { useEffect, useState } from "react";
import { useApi } from "../../api/ApiProvider";
import type { OpenSourceResponse } from "../../gen/ui/v1/ui_pb";
import { describeSourceError, splitLines } from "./source";

/** 開いたソースコードの状態。outside はリポジトリの外のファイル。 */
export type SourcePageState =
  | { state: "loading" }
  | { state: "failed"; message: string }
  | { state: "outside" }
  | { state: "loaded"; page: OpenSourceResponse; lines: string[] };

/**
 * component の file を開き、line の permalink とともに読む。位置を変えるときは、呼ぶ部品を key で作り直す
 * （読み直すあいだ、前の位置の中身を出さないため）。
 */
export function useSourcePage(component: string, file: string, line: number): SourcePageState {
  const { sources } = useApi();
  const [state, setState] = useState<SourcePageState>({ state: "loading" });
  useEffect(() => {
    const controller = new AbortController();
    sources.openSource({ component, file, line: BigInt(line) }, { signal: controller.signal }).then(
      (page) => {
        if (controller.signal.aborted) {
          return;
        }
        setState(
          page.outsideRepository ? { state: "outside" } : { state: "loaded", page, lines: splitLines(page.content) },
        );
      },
      (err: unknown) => {
        if (!controller.signal.aborted) {
          setState({ state: "failed", message: describeSourceError("ソースコードの読み込み", err) });
        }
      },
    );
    return () => controller.abort();
  }, [sources, component, file, line]);
  return state;
}
