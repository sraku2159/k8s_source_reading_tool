import { useEffect, useEffectEvent } from "react";
import { sortedStops, stopKey } from "./breakpoints";
import { useBreakpoints } from "./useBreakpoints";

/**
 * 止まり stop（stopKey の値）が終わったら onEnded を呼ぶ。ほかの画面で続きを実行したときも呼ぶ。止まったところの中身を
 * 出している部品が自分で使い、ブレークポイントの一覧を出している画面があるかどうかによらないようにする。
 */
export function useStopEnded(stop: string, onEnded: () => void) {
  const { list, stops } = useBreakpoints();
  const ended = list.state === "loaded" && !sortedStops(stops).some((s) => stopKey(s) === stop);
  const notify = useEffectEvent(onEnded);
  useEffect(() => {
    if (ended) {
      notify();
    }
  }, [ended]);
}
