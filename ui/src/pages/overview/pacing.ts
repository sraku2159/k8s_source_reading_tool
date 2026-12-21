import type { PositionState } from "./currentPosition";

/**
 * 全体図に出す強調の待ち行列。処理の位置は1秒に何十回も届くので、届いたとおりに強調を替えると目で追えない。
 * そこで、出した強調を少なくとも決まった長さ残し、そのあいだに届いた位置は順に並べておいて、1つずつ出す。
 *
 * shown は今出している位置、shownAt はそれを出した時刻（ms）、waiting はまだ出していない位置（古い順）。skipped は、
 * 並べきれずに飛ばした位置の数（今のトレースの中で）。
 */
export interface PacedState {
  shown: PositionState;
  shownAt: number;
  waiting: readonly PositionState[];
  skipped: number;
}

export interface PacingOptions {
  /** 1つの強調を少なくとも残す長さ（ms）。 */
  dwellMs: number;
  /** 強調を消す位置（current のない位置）を出すまでに、前の強調を残す長さ（ms）。 */
  idleMs: number;
  /**
   * 並べておく位置の数の上限（表示の遅れが際限なく増えないように）。いっぱいのときは、最後に並べた位置を新しい位置と
   * 置き換える。処理の始まりからの順は残し、最後は今の位置に追いつくようにするため。
   */
  maxWaiting: number;
}

/** 強調が処理にどれだけ遅れているか。waiting はまだ出していない位置の数、skipped は飛ばした位置の数。 */
export interface PaceSummary {
  waiting: number;
  skipped: number;
}

/** state の遅れ。 */
export function paceSummary(state: PacedState): PaceSummary {
  return { waiting: state.waiting.length, skipped: state.skipped };
}

/**
 * 遅れを利用者に伝える文。遅れていなければ undefined。強調が実際の処理と同じ時に動いていないことが分かるようにする。
 */
export function paceNote({ waiting, skipped }: PaceSummary): string | undefined {
  const parts = [
    waiting > 0 ? `強調は通った順に1つずつ進めるため、実際の処理より遅れています（あと ${waiting} か所）。` : "",
    skipped > 0 ? `順番待ちの数が上限を超えたため、途中の ${skipped} か所は強調せずに飛ばしました。` : "",
  ].join("");
  return parts === "" ? undefined : parts;
}

export const initialPacedState: PacedState = { shown: { retired: [] }, shownAt: 0, waiting: [], skipped: 0 };

/**
 * 新しい位置 next を並べた状態を返す。next はそのときの処理の位置そのもの（reducePosition の結果）。
 *
 * - 別のトレースに乗り換えたら、並べていた前のトレースの位置は捨て、新しい位置をすぐに出す（直前の送信の処理を見たいので）。
 * - 同じコンポーネントの中で関数だけが進んだ位置は、最後に並べた位置（なければ出している位置）と置き換える。図の強調は
 *   変わらないので、待たせる意味がない。
 * - 同じ2つのコンポーネントのあいだを行き来しているあいだ（kube-apiserver と etcd の往復など）は、最後に並べた位置と
 *   置き換え、1つの強調にまとめる。出している位置とは置き換えないので、線の上の点の向きが替わるのも決まった長さに1回まで。
 * - それ以外は後ろに並べる。上限まで並んでいれば、最後に並べた位置と置き換え、飛ばした数に1を足す。並べた位置が
 *   出せる時刻になっていれば、続けて出す（advance）。
 */
export function enqueue(state: PacedState, next: PositionState, now: number, options: PacingOptions): PacedState {
  const tail = state.waiting.at(-1);
  if (next.traceId !== (tail ?? state.shown).traceId) {
    return { shown: next, shownAt: now, waiting: [], skipped: 0 };
  }
  if (sameHighlight(tail ?? state.shown, next)) {
    return tail === undefined
      ? { ...state, shown: next }
      : advance({ ...state, waiting: [...state.waiting.slice(0, -1), next] }, now, options);
  }
  if (tail !== undefined && sameEnds(tail, next)) {
    return advance({ ...state, waiting: [...state.waiting.slice(0, -1), next] }, now, options);
  }
  if (state.waiting.length >= options.maxWaiting) {
    const waiting = [...state.waiting.slice(0, options.maxWaiting - 1), next];
    return advance({ ...state, waiting, skipped: state.skipped + 1 }, now, options);
  }
  return advance({ ...state, waiting: [...state.waiting, next] }, now, options);
}

/** 先頭に並べた位置を出せる時刻になっていれば、それを出した状態を返す。なっていなければ state をそのまま返す。 */
export function advance(state: PacedState, now: number, options: PacingOptions): PacedState {
  const due = nextDue(state, options);
  if (due === undefined || now < due) {
    return state;
  }
  const [shown, ...waiting] = state.waiting;
  return shown === undefined ? state : { ...state, shown, shownAt: now, waiting };
}

/** 先頭に並べた位置を出せる時刻（ms）。並べた位置がなければ undefined。強調を消す位置は、前の強調を idleMs 残してから出す。 */
export function nextDue(state: PacedState, options: PacingOptions): number | undefined {
  const head = state.waiting[0];
  if (head === undefined) {
    return undefined;
  }
  return state.shownAt + (head.current === undefined ? options.idleMs : options.dwellMs);
}

/** a と b で、図の強調（今のコンポーネントと直前のコンポーネント）が同じか。関数の違いは問わない。 */
function sameHighlight(a: PositionState, b: PositionState): boolean {
  return a.traceId === b.traceId && a.current?.component === b.current?.component && a.previous === b.previous;
}

/** a と b が、同じトレースで、同じ2つのコンポーネントを結ぶ線を強調するか（向きは問わない）。 */
function sameEnds(a: PositionState, b: PositionState): boolean {
  if (a.traceId !== b.traceId || a.current === undefined || b.current === undefined) {
    return false;
  }
  if (a.previous === undefined || b.previous === undefined) {
    return false;
  }
  const ends = new Set([a.current.component, a.previous]);
  return ends.has(b.current.component) && ends.has(b.previous) && b.current.component !== b.previous;
}
