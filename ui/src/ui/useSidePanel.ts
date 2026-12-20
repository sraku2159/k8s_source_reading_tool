import { useSearchParams } from "react-router";
import { panelParam } from "./sidePanel";

/**
 * URL のクエリ（panel）に持つ、横のパネルの開いているタブと、タブを選ぶ関数。parse はクエリの値をタブにする
 * （sidePanel.ts の parsePanel）。ほかのクエリはそのまま残す。
 */
export function useSidePanel<P extends string>(
  parse: (value: string | null) => P,
): [P, (value: string | null) => void] {
  const [params, setParams] = useSearchParams();
  const select = (value: string | null) =>
    setParams((p) => {
      const next = new URLSearchParams(p);
      next.set(panelParam, parse(value));
      return next;
    });
  return [parse(params.get(panelParam)), select];
}
