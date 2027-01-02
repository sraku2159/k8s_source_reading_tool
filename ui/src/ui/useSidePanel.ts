import { useSearchParams } from "react-router";
import { panelParam } from "./sidePanel";

/**
 * URL のクエリ（panel）に持つ、横のパネルの開いているタブと、タブを選ぶ関数。parse はクエリの値をタブにする
 * （sidePanel.ts の parsePanel）。ほかのクエリはそのまま残す。押さずに自動で替えるときは replace にし、ブラウザの履歴を増やさない。
 */
export function useSidePanel<P extends string>(
  parse: (value: string | null) => P,
): [P, (value: string | null, options?: { replace: boolean }) => void] {
  const [params, setParams] = useSearchParams();
  const select = (value: string | null, options?: { replace: boolean }) =>
    setParams((p) => {
      const next = new URLSearchParams(p);
      next.set(panelParam, parse(value));
      return next;
    }, options);
  return [parse(params.get(panelParam)), select];
}
