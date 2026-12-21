import { useCallback } from "react";
import { useApi } from "../../api/ApiProvider";
import { useFetched, type Loadable } from "../../api/loadable";
import type { Trace } from "../../gen/ui/v1/ui_pb";
import { describeTraceError } from "../trace/traceView";
import { draftSubgoals, type SubgoalDraft } from "./subgoalDrafts";

/** トレース traceId から作った下書き。trace は、範囲を調整するときにステップを並べるのに使う。 */
export type DraftResult = Loadable<{ trace: Trace; drafts: SubgoalDraft[] }>;

const failure = (err: unknown) => describeTraceError("下書きに使うトレースの取得", err);

/**
 * トレース traceId を関係しない処理も含めて読み（読む画面と同じステップの並び）、サブゴールを下書きする。説明は、
 * トレースに出てくるコンポーネントの観測する箇所の一覧（ListProbes）から引く。一覧を読めないコンポーネント（クラスタを
 * まだビルドしていないときなど）は、説明なしとして下書きする（「コンポーネント: 関数名」になる）。
 */
export function useSubgoalDraft(traceId: string): DraftResult {
  const { traces, probes } = useApi();
  const fetch = useCallback(
    async (signal: AbortSignal) => {
      const { trace } = await traces.getTrace({ id: traceId, includeUnrelated: true }, { signal });
      if (!trace) {
        throw new Error("trace is missing");
      }
      const components = [...new Set(trace.steps.map((s) => s.component))];
      const listed = await Promise.all(
        components.map((component) =>
          probes.listProbes({ component }, { signal }).then(
            (res) => res.probes,
            () => [],
          ),
        ),
      );
      const descriptions = new Map(
        listed
          .flat()
          .map((p) => [`${p.definition?.component}\u0000${p.definition?.id}`, p.definition?.description ?? ""]),
      );
      const drafts = draftSubgoals(trace, (s) => descriptions.get(`${s.component}\u0000${s.probe}`) ?? "");
      return { trace, drafts };
    },
    [traces, probes, traceId],
  );
  return useFetched(traceId, fetch, failure);
}
