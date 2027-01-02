import type { ReactNode } from "react";
import { BreakpointsContext, useBreakpointsState } from "./breakpointsStore";

/** ブレークポイントの一覧と止まっているコンポーネントを持つ範囲。Layout が置く。 */
export function BreakpointsProvider({ children }: { children: ReactNode }) {
  return <BreakpointsContext value={useBreakpointsState()}>{children}</BreakpointsContext>;
}
