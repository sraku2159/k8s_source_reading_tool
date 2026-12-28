import { create } from "@bufbuild/protobuf";
import type { Loss, Step } from "../../gen/trace/v1/trace_pb";
import { RepetitionSchema, type Repetition, type Trace, type Unreadable } from "../../gen/ui/v1/ui_pb";
import { toNanos } from "./traceView";
import type { FailureNotice } from "../../api/failure";

/** items の後ろに、incoming のうち ID がまだないものを、届いた順に足した新しい配列を返す。 */
function mergeById<T extends { id: string }>(items: readonly T[], incoming: readonly T[]): T[] {
  const seen = new Set(items.map((s) => s.id));
  const merged = [...items];
  for (const s of incoming) {
    if (!seen.has(s.id)) {
      seen.add(s.id);
      merged.push(s);
    }
  }
  return merged;
}

/**
 * steps に、incoming のうち ID がまだないステップを足し、時刻の順に並べた新しい配列を返す。イベントはコンポーネントごとに別の
 * ストリームで届くので、届いた順は処理が起きた順と違うことがある。
 */
export function mergeSteps(steps: readonly Step[], incoming: readonly Step[]): Step[] {
  return inTimeOrder(mergeById(steps, incoming));
}

/**
 * steps を時刻の順に並べる。記録の途中はまだ関連付けがないので、バックエンドの
 * domain.Trace.InFlowOrder も時刻の順に並べる。同じ時刻のものは渡された順を保ち、時刻の
 * ないステップは、渡された順で前にあるステップのすぐ後に置く。
 */
export function inTimeOrder(steps: readonly Step[]): Step[] {
  let last = 0n;
  const timed = steps.map((step) => {
    last = step.time ? toNanos(step.time) : last;
    return { step, at: last };
  });
  return timed.toSorted((a, b) => (a.at < b.at ? -1 : a.at > b.at ? 1 : 0)).map((t) => t.step);
}

/** workqueue のキーの関連付けのキーの種類（domain.KeyWorkqueueKey）。 */
const workqueueKey = "workqueue-key";

/**
 * 同じ観測する箇所（コンポーネントと probe）を、同じ workqueue のキーについて2回以上通ったステップの組を、組の
 * 最初のステップの順に返す。バックエンドの domain.Trace.Repetitions と同じ決まりで、別のキー（別の対象）の処理、
 * workqueue のキーを持たないステップは数えない。
 * 記録の途中にイベントで足したステップの分を、GetTrace を取り直さずに表示するために使う。
 */
export function repetitionsOf(steps: readonly Step[]): Repetition[] {
  const groups = new Map<string, { component: string; probe: string; key: string; steps: string[] }>();
  for (const s of steps) {
    const key = s.keys.find((k) => k.kind === workqueueKey)?.value;
    if (key === undefined) {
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
 * trace のステップに、incoming のうちまだないステップを時刻の順に足した新しいトレースを返す。足したときは、
 * 繰り返しの組も足したあとのステップで数え直す。足すものがなければ trace をそのまま返す。
 */
export function appendSteps(trace: Trace, incoming: readonly Step[]): Trace {
  const steps = mergeSteps(trace.steps, incoming);
  if (steps.length === trace.steps.length) {
    return trace;
  }
  return { ...trace, steps, repetitions: repetitionsOf(steps) };
}

/**
 * trace の捨てた数の通知（losses）の後ろに、incoming のうちまだないものを足した新しいトレースを返す。足すものが
 * なければ trace をそのまま返す。
 */
export function appendLosses(trace: Trace, incoming: readonly Loss[]): Trace {
  const losses = mergeById(trace.losses, incoming);
  return losses.length === trace.losses.length ? trace : { ...trace, losses };
}

/** GetTrace でまだ一度も読めていないあいだに、trace-step と trace-loss のイベントで届いたステップと捨てた数の通知。 */
interface Pending {
  pending: readonly Step[];
  pendingLosses: readonly Loss[];
}

/** トレースのページの状態。 */
export type TraceState =
  /** GetTrace の応答を待っている。 */
  | ({ state: "loading" } & Pending)
  /**
   * 読めなかった。イベントが欠けたときなどに取り直すので、そのあいだに届いたものも溜める。unreadable は、保存先にあるのに
   * 読めないトレース（ファイルが壊れているなど）。ほかの理由なら空。
   */
  | ({ state: "failed"; failure: FailureNotice; unreadable: readonly Unreadable[] } & Pending)
  /** reloadError は、取り直しに失敗したときの通知（前に読んだトレースは出したままにする）。 */
  | { state: "loaded"; trace: Trace; reloadError?: FailureNotice };

export type TraceAction =
  | { type: "fetched"; trace: Trace }
  | { type: "fetchFailed"; failure: FailureNotice; unreadable?: readonly Unreadable[] }
  /** 記録の途中のトレースにステップが加わった（trace-step のイベント）。 */
  | { type: "stepAdded"; step: Step }
  /** 記録の途中のトレースに捨てた数の通知が加わった（trace-loss のイベント）。 */
  | { type: "lossAdded"; loss: Loss };

export const initialTraceState: TraceState = { state: "loading", pending: [], pendingLosses: [] };

/**
 * トレースのページの状態を進める。GetTrace の応答とイベントは、どちらが先に届いてもよい。応答のステップと
 * 捨てた数の通知を正として、それまでにイベントで届いたもののうち応答にないものを足す（同じ ID は1つにする）。
 */
export function traceReducer(state: TraceState, action: TraceAction): TraceState {
  switch (action.type) {
    case "fetched": {
      const known = state.state === "loaded" ? state.trace.steps : state.pending;
      const knownLosses = state.state === "loaded" ? state.trace.losses : state.pendingLosses;
      return {
        state: "loaded",
        trace: appendLosses(appendSteps(action.trace, known), knownLosses),
      };
    }
    case "fetchFailed":
      return state.state === "loaded"
        ? { ...state, reloadError: action.failure }
        : { ...state, state: "failed", failure: action.failure, unreadable: action.unreadable ?? [] };
    case "stepAdded":
      return withIncoming(
        state,
        (waiting) => ({ ...waiting, pending: mergeSteps(waiting.pending, [action.step]) }),
        (trace) => appendSteps(trace, [action.step]),
      );
    case "lossAdded":
      return withIncoming(
        state,
        (waiting) => ({ ...waiting, pendingLosses: mergeById(waiting.pendingLosses, [action.loss]) }),
        (trace) => appendLosses(trace, [action.loss]),
      );
  }
}

/**
 * イベントで届いたものを状態に入れる。まだ一度も読めていないあいだは toPending で溜め、読んだあとは toTrace でトレースに
 * 足す（足すものがなく同じトレースが返れば、同じ状態を返す）。
 */
function withIncoming(
  state: TraceState,
  toPending: (waiting: Exclude<TraceState, { state: "loaded" }>) => TraceState,
  toTrace: (trace: Trace) => Trace,
): TraceState {
  if (state.state !== "loaded") {
    return toPending(state);
  }
  const trace = toTrace(state.trace);
  return trace === state.trace ? state : { ...state, trace };
}
