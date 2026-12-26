import { Code, ConnectError } from "@connectrpc/connect";
import { useEffect, useState } from "react";
import { useApi } from "../../api/ApiProvider";
import type { OpenSourceResponse } from "../../gen/ui/v1/ui_pb";
import { describeSourceError, splitLines } from "./source";
import { traceSourceMissingNote, useSourceTrace } from "./sourceTrace";
import type { FailureNotice } from "../../api/failure";

/** 開いたソースコードの状態。outside はリポジトリの外のファイル。 */
export type SourcePageState =
  | { state: "loading" }
  | { state: "failed"; failure: FailureNotice }
  | { state: "outside" }
  | { state: "loaded"; page: OpenSourceResponse; lines: string[] };

/**
 * component の file を開き（トレースから開いたときは、記録したときのソースで。SourceTraceContext）、line の permalink とともに読む。位置を変えるときは、呼ぶ部品を key で作り直す
 * （読み直すあいだ、前の位置の中身を出さないため）。
 */
export function useSourcePage(component: string, file: string, line: number): SourcePageState {
  const { sources } = useApi();
  const traceId = useSourceTrace();
  const [state, setState] = useState<SourcePageState>({ state: "loading" });
  useEffect(() => {
    const controller = new AbortController();
    sources.openSource({ component, file, line: BigInt(line), traceId }, { signal: controller.signal }).then(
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
          const note = traceId !== "" && ConnectError.from(err).code === Code.NotFound ? traceSourceMissingNote : "";
          const failure = describeSourceError("ソースコードの読み込み", err);
          setState({ state: "failed", failure: { ...failure, text: failure.text + note } });
        }
      },
    );
    return () => controller.abort();
  }, [sources, component, file, line, traceId]);
  return state;
}
