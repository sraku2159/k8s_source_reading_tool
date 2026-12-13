import { useOutletContext } from "react-router";
import type { TraceState } from "./traceState";

/**
 * トレースのページが子のページ（ステップなど）に渡すもの。子のページは、トレースを取り直さずに、親が読んで
 * イベントで足していくトレースを使う。
 */
export interface TraceOutlet {
  trace: TraceState;
}

/** 親のトレースのページが渡したものを返す。トレースのページの外で開いたときは undefined。 */
export function useTraceOutlet(): TraceOutlet | undefined {
  return useOutletContext<TraceOutlet | undefined>();
}
