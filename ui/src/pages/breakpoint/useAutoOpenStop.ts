import { useState } from "react";
import type { BreakpointStopped } from "../../gen/ui/v1/ui_pb";
import { advanceAutoOpen, dismissStops, initialAutoOpen } from "./autoOpen";
import { stopKey, stopsInOrder } from "./breakpoints";
import { useBreakpoints } from "./useBreakpoints";

/** 止まったところのコードを自動で開くことの状態と操作。 */
export interface AutoOpenStop {
  /** これからコードを開く止まりのキー。 */
  opening: string | undefined;
  /** 止まっているもののうち、コードを出しても開いてもいないもの。止まった時刻の順。 */
  waiting: readonly BreakpointStopped[];
  /** 止まり stop（stopKey の値）のコードを、ボタンを押して開く。 */
  open: (stop: string) => void;
  /** 開き終えたか、開けなかった。 */
  settle: () => void;
  /** 今止まっているものを、自動では開かない。 */
  dismiss: () => void;
}

/**
 * 読む画面で、止まったところのコードを自動で開く（autoOpen.ts の順番）。shown は、今コードを出している止まりのキー、
 * typing は、文字を打っている途中かもしれないか。
 */
export function useAutoOpenStop(shown: string | undefined, typing: boolean): AutoOpenStop {
  const { list, stops } = useBreakpoints();
  const [state, setState] = useState(initialAutoOpen);
  const ordered = stopsInOrder(stops);
  const keys = list.state === "loaded" ? ordered.map(stopKey) : undefined;
  const next = advanceAutoOpen(state, { stops: keys, showing: shown !== undefined, typing });
  if (next !== state) {
    setState(next);
  }
  const settle = () => setState((s) => ({ ...s, opening: undefined }));
  return {
    opening: next.opening?.stop,
    waiting: ordered.filter((s) => stopKey(s) !== shown && stopKey(s) !== next.opening?.stop),
    open: (stop) => setState((s) => ({ ...s, opening: { stop, asked: true } })),
    settle,
    dismiss: () => setState((s) => dismissStops(s, keys)),
  };
}
