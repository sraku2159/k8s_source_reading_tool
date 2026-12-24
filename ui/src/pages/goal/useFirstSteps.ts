import { useCallback } from "react";
import { useApi } from "../../api/ApiProvider";
import { useFetched } from "../../api/loadable";
import type { GoalStepRange, Trace } from "../../gen/ui/v1/ui_pb";
import { describeTraceError } from "../trace/traceView";
import { firstStepOf } from "./stepRange";

const failure = (err: unknown) => describeTraceError("範囲のトレースの取得", err);

/** サブゴールの範囲を読み始めるステップ。 */
export interface FirstSteps {
  /** 範囲を読み始めるステップの ID。そのために要るトレースを読んでいるあいだは undefined。 */
  of: (range: GoalStepRange) => string | undefined;
  /** 読めないトレース（消したものなど）があり、保存したときの始まり（from）で代えた範囲があるか。 */
  fellBack: boolean;
}

/**
 * サブゴールの範囲を読み始めるステップを決める。範囲のステップをすべて持つ範囲は from から読む。stepIds を足す前に保存した
 * 範囲は、並べ直したトレースでは from が最初とは限らないので、そのトレースを読んで決める（firstStepOf）。読めないトレース
 * では from にする。
 */
export function useFirstSteps(ranges: readonly GoalStepRange[]): FirstSteps {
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
      return {
        traces: new Map(read.flatMap((t): [string, Trace][] => (t ? [[t.id, t]] : []))),
        fellBack: read.includes(undefined),
      };
    },
    [traces, key],
  );
  const loaded = useFetched(key, fetch, failure);
  const firstOf = (range: GoalStepRange): string | undefined => {
    if (range.stepIds.length > 0 || loaded.state === "failed") {
      return range.from;
    }
    if (loaded.state === "loading") {
      return undefined;
    }
    const trace = loaded.traces.get(range.trace);
    return trace ? firstStepOf(trace, range) : range.from;
  };
  return { of: firstOf, fellBack: loaded.state === "failed" || (loaded.state === "loaded" && loaded.fellBack) };
}
