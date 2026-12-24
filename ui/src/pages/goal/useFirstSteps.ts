import { useCallback } from "react";
import { useApi } from "../../api/ApiProvider";
import { useFetched } from "../../api/loadable";
import type { GoalStepRange, Trace } from "../../gen/ui/v1/ui_pb";
import { describeTraceError } from "../trace/traceView";
import { firstStepOf } from "./stepRange";

const failure = (err: unknown) => describeTraceError("範囲のトレースの取得", err);

/**
 * サブゴールの範囲を読み始めるステップの ID を返す関数。範囲のステップをすべて持つ範囲は from から読む。stepIds を足す前に
 * 保存した範囲は、並べ直したトレースでは from が最初とは限らないので、そのトレースを読んで決める（firstStepOf）。
 * 読めるまでと、読めないトレース（消したものなど）では from を返す。
 */
export function useFirstSteps(ranges: readonly GoalStepRange[]): (range: GoalStepRange) => string {
  const { traces } = useApi();
  const key = [...new Set(ranges.filter((r) => r.stepIds.length === 0).map((r) => r.trace))].join("\u0000");
  const fetch = useCallback(
    async (signal: AbortSignal) => {
      const ids = key === "" ? [] : key.split("\u0000");
      const read = await Promise.all(
        ids.map((id) =>
          traces.getTrace({ id, includeUnrelated: true }, { signal }).then(
            (res) => res.trace,
            () => undefined,
          ),
        ),
      );
      return { traces: new Map(read.flatMap((t): [string, Trace][] => (t ? [[t.id, t]] : []))) };
    },
    [traces, key],
  );
  const loaded = useFetched(key, fetch, failure);
  return (range) => {
    const trace = loaded.state === "loaded" && range.stepIds.length === 0 ? loaded.traces.get(range.trace) : undefined;
    return trace ? firstStepOf(trace, range) : range.from;
  };
}
