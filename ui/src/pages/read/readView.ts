import type { Trace } from "../../gen/ui/v1/ui_pb";
import type { StepRef } from "../trace/stepView";

/** 読む画面の横のパネルのタブ。values は今のフレームの値、steps は前後のステップ。 */
export type SidePanel = "values" | "steps";

/** 開いているタブを持つ URL のクエリの名前。 */
export const panelParam = "panel";

/** タブの並び（表示する順）。 */
export const sidePanels: readonly SidePanel[] = ["values", "steps"];

/** クエリの値をタブにする。知らない値や、ないときは values。 */
export function parseSidePanel(value: string | null): SidePanel {
  return sidePanels.find((p) => p === value) ?? "values";
}

/** ステップ stepId の読む画面の URL。panel を渡したら、そのタブを開いた URL にする。 */
export function readUrl(traceId: string, stepId: string, panel?: SidePanel): string {
  const path = `/traces/${encodeURIComponent(traceId)}/read/${encodeURIComponent(stepId)}`;
  return panel ? `${path}?${panelParam}=${panel}` : path;
}

/** 時間の順（記録した順）で、ステップの前と次のステップ。端のステップでは片方が undefined。 */
export interface NeighborSteps {
  previous?: StepRef;
  next?: StepRef;
}

/** トレースの中で、ステップ stepId の前と次のステップを返す。トレースにないステップなら、どちらも undefined。 */
export function neighborSteps(trace: Trace, stepId: string): NeighborSteps {
  const index = trace.steps.findIndex((s) => s.id === stepId);
  if (index < 0) {
    return {};
  }
  const at = (i: number): StepRef | undefined => {
    const step = trace.steps[i];
    return step ? { id: step.id, order: i + 1, step } : undefined;
  };
  return { previous: at(index - 1), next: at(index + 1) };
}
