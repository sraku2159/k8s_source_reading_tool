import { create } from "@bufbuild/protobuf";
import type { Step } from "../../gen/trace/v1/trace_pb";
import { RepetitionSchema, type Repetition, type Trace } from "../../gen/ui/v1/ui_pb";

/** steps の後ろに、incoming のうち ID がまだないステップを、届いた順に足した新しい配列を返す。 */
export function mergeSteps(steps: readonly Step[], incoming: readonly Step[]): Step[] {
  const seen = new Set(steps.map((s) => s.id));
  const merged = [...steps];
  for (const s of incoming) {
    if (!seen.has(s.id)) {
      seen.add(s.id);
      merged.push(s);
    }
  }
  return merged;
}

/** workqueue のキーの関連付けのキーの種類（domain.KeyWorkqueueKey）。 */
const workqueueKey = "workqueue-key";

/**
 * 同じ観測する箇所（コンポーネントと probe）を、同じ workqueue のキーについて2回以上通ったステップの組を、組の
 * 最初のステップの順に返す。バックエンドの domain.Trace.Repetitions と同じ決まりで、別のキー（別の対象）の処理、
 * workqueue のキーを持たないステップ、取りこぼしたイベントのステップ（lost）は数えない。
 * 記録の途中にイベントで足したステップの分を、GetTrace を取り直さずに表示するために使う。
 */
export function repetitionsOf(steps: readonly Step[]): Repetition[] {
  const groups = new Map<string, { component: string; probe: string; key: string; steps: string[] }>();
  for (const s of steps) {
    const key = s.keys.find((k) => k.kind === workqueueKey)?.value;
    if (s.lost > 0n || key === undefined) {
      continue;
    }
    const point = JSON.stringify([s.component, s.probe, key]);
    const group = groups.get(point) ?? { component: s.component, probe: s.probe, key, steps: [] };
    groups.set(point, { ...group, steps: [...group.steps, s.id] });
  }
  // Map は最初に足した順を保つので、組の最初のステップの順になる。
  return [...groups.values()].filter((g) => g.steps.length >= 2).map((g) => create(RepetitionSchema, g));
}

/**
 * trace のステップの後ろに、incoming のうちまだないステップを足した新しいトレースを返す。足したときは、
 * 繰り返しの組も足したあとのステップで数え直す。足すものがなければ trace をそのまま返す。
 */
export function appendSteps(trace: Trace, incoming: readonly Step[]): Trace {
  const steps = mergeSteps(trace.steps, incoming);
  if (steps.length === trace.steps.length) {
    return trace;
  }
  return { ...trace, steps, repetitions: repetitionsOf(steps) };
}

/** トレースのページの状態。 */
export type TraceState =
  /** GetTrace の応答を待っている。pending は、そのあいだに trace-step のイベントで届いたステップ。 */
  | { state: "loading"; pending: readonly Step[] }
  | { state: "failed"; message: string }
  /** reloadError は、取り直しに失敗したときの文（前に読んだトレースは出したままにする）。 */
  | { state: "loaded"; trace: Trace; reloadError?: string };

export type TraceAction =
  | { type: "fetched"; trace: Trace }
  | { type: "fetchFailed"; message: string }
  /** 記録の途中のトレースにステップが加わった（trace-step のイベント）。 */
  | { type: "stepAdded"; step: Step };

export const initialTraceState: TraceState = { state: "loading", pending: [] };

/**
 * トレースのページの状態を進める。GetTrace の応答とイベントは、どちらが先に届いてもよい。応答のステップを
 * 正として、それまでにイベントで届いたステップのうち応答にないものを後ろに足す（同じ ID は1つにする）。
 */
export function traceReducer(state: TraceState, action: TraceAction): TraceState {
  switch (action.type) {
    case "fetched": {
      const known = state.state === "loaded" ? state.trace.steps : state.state === "loading" ? state.pending : [];
      return { state: "loaded", trace: appendSteps(action.trace, known) };
    }
    case "fetchFailed":
      return state.state === "loaded"
        ? { ...state, reloadError: action.message }
        : { state: "failed", message: action.message };
    case "stepAdded":
      switch (state.state) {
        case "loading":
          return { ...state, pending: mergeSteps(state.pending, [action.step]) };
        case "loaded": {
          const trace = appendSteps(state.trace, [action.step]);
          return trace === state.trace ? state : { ...state, trace };
        }
        case "failed":
          return state;
      }
  }
}
