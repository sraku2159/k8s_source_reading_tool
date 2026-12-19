import type { Access } from "../../gen/trace/v1/trace_pb";
import type { Trace } from "../../gen/ui/v1/ui_pb";
import type { StepRef } from "../trace/stepView";
import { positionAmong, unrelatedIds, unrelatedParam } from "../trace/traceView";

/**
 * 読む画面の横のパネルのタブ。variables は今のフレームの変数、steps は前後のステップ、definition は開いた定義のソース、
 * probes は今のステップのコンポーネントの観測する箇所、breakpoints はブレークポイント、snapshots はスナップショット
 * （docs/decisions/0023-goal-driven-reading.md の 6）。
 */
export type SidePanel = "variables" | "steps" | "definition" | "probes" | "breakpoints" | "snapshots";

/** 開いているタブを持つ URL のクエリの名前。 */
export const panelParam = "panel";

/** 真ん中に開いているスタックのフレームを持つ URL のクエリの名前。0 がいちばん上のフレーム（観測した関数）で、1 がその呼び出し元。 */
export const frameParam = "frame";

/**
 * クエリの値を、スタックのフレームの番号にする。数でない値、負の値、ないときは 0（いちばん上のフレーム）。
 * depth（スタックのフレームの数）より大きい値は、いちばん外のフレームにする。スタックがなければ 0。
 */
export function parseFrameIndex(value: string | null, depth: number): number {
  const n = value === null || !/^\d+$/.test(value) ? 0 : Number(value);
  return Math.max(0, Math.min(n, depth - 1));
}

/** タブの並び（表示する順）。 */
export const sidePanels: readonly SidePanel[] = [
  "variables",
  "steps",
  "definition",
  "probes",
  "breakpoints",
  "snapshots",
];

/** タブの前の名前。前の名前で作った URL（panel=values）も開けるよう、今のタブに読み替える。 */
const sidePanelAliases: Readonly<Record<string, SidePanel>> = { values: "variables" };

/** クエリの値をタブにする。前の名前は今のタブに読み替え、知らない値や、ないときは variables。 */
export function parseSidePanel(value: string | null): SidePanel {
  const found = sidePanels.find((p) => p === value);
  if (found) {
    return found;
  }
  return (
    (value !== null && Object.hasOwn(sidePanelAliases, value) ? sidePanelAliases[value] : undefined) ?? "variables"
  );
}

/**
 * ステップ stepId の読む画面の URL。panel を渡したら、そのタブを開いた URL にする。showUnrelated なら、関係しない処理も
 * 出す URL にする（トレースのページの「関係しない処理も出す」と同じ unrelated=show）。
 */
export function readUrl(traceId: string, stepId: string, panel?: SidePanel, showUnrelated = false): string {
  const path = `/traces/${encodeURIComponent(traceId)}/read/${encodeURIComponent(stepId)}`;
  const query = new URLSearchParams();
  if (panel) {
    query.set(panelParam, panel);
  }
  if (showUnrelated) {
    query.set(unrelatedParam, "show");
  }
  const q = query.toString();
  return q ? `${path}?${q}` : path;
}

/**
 * 読む画面の時間の順に並べるステップ。トレースのページと同じく、関係しないステップ（Result.unrelated）は、showUnrelated
 * でなければ除く。ただし、開いているステップ stepId は、関係しなくても残す（そのステップの前後を出すため）。
 */
function visibleSteps(trace: Trace, stepId: string, showUnrelated: boolean) {
  const unrelated = unrelatedIds(trace);
  return trace.steps
    .map((step, i) => ({ step, order: i + 1 }))
    .filter(({ step }) => showUnrelated || step.id === stepId || !unrelated.has(step.id));
}

/** 時間の順（記録した順）で、ステップの前と次のステップ。端のステップでは片方が undefined。 */
export interface NeighborSteps {
  previous?: StepRef;
  next?: StepRef;
}

/**
 * トレースの中で、ステップ stepId の前と次のステップを返す。関係しないステップは、showUnrelated でなければ飛ばす
 * （visibleSteps）。order は、すべてのステップで振った番号（トレースのページと同じ）。トレースにないステップなら、
 * どちらも undefined。
 */
export function neighborSteps(trace: Trace, stepId: string, showUnrelated = false): NeighborSteps {
  const steps = visibleSteps(trace, stepId, showUnrelated);
  const index = steps.findIndex(({ step }) => step.id === stepId);
  if (index < 0) {
    return {};
  }
  const at = (i: number): StepRef | undefined => {
    const v = steps[i];
    return v ? { id: v.step.id, order: v.order, step: v.step } : undefined;
  };
  return { previous: at(index - 1), next: at(index + 1) };
}

/** ステップの前後のアクセス。before は前のステップとのあいだ、after は次のステップとのあいだ。どちらも足した順。 */
export interface NeighborAccesses {
  before: Access[];
  after: Access[];
}

/**
 * トレースの中で、ステップ stepId の前後のアクセスを返す。トレースのページの並び（interleaveMarks）と同じく、アクセスは
 * その時刻より後の時刻を持つ最初のステップの前に置くので、どのアクセスも、隣り合う2つのステップのあいだの1か所に入る。
 * 最初のステップの before は、それより前のすべてのアクセス、最後のステップの after は、それより後のすべてのアクセス
 * （時刻のないアクセスを含む）。並べるステップと出すアクセスは、neighborSteps と同じく、showUnrelated でなければ関係
 * しないものを除く。トレースにないステップなら、どちらも空。
 */
export function neighborAccesses(trace: Trace, stepId: string, showUnrelated = false): NeighborAccesses {
  const steps = visibleSteps(trace, stepId, showUnrelated).map(({ step }) => step);
  const index = steps.findIndex((s) => s.id === stepId);
  if (index < 0) {
    return { before: [], after: [] };
  }
  const unrelated = unrelatedIds(trace);
  const placed = trace.accesses
    .filter((access) => showUnrelated || !unrelated.has(access.id))
    .map((access) => ({ access, at: positionAmong(steps, access.time) }));
  const at = (i: number) => placed.filter((p) => p.at === i).map((p) => p.access);
  return { before: at(index), after: at(index + 1) };
}
