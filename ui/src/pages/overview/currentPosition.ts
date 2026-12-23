import type { CurrentPosition } from "../../gen/ui/v1/ui_pb";

/** 処理が今通っている位置。function は通っている関数の名前（分からなければ空）。 */
export interface Position {
  component: string;
  function: string;
}

/**
 * 全体図で強調する処理の位置。追っているトレースの今の位置と、その前に通ったコンポーネント（あれば）を持つ。
 * retired は、追うのをやめたトレースの ID（新しい順、上限 retiredLimit 件）。interrupted は、current のあとにイベントが
 * 欠けたこと（次の位置とのあいだに、ほかのコンポーネントを通ったかもしれない）。
 */
export interface PositionState {
  traceId?: string;
  current?: Position;
  previous?: string;
  retired: readonly string[];
  interrupted?: true;
}

/** current-position のイベントが届いたことと、しばらくイベントが届かなかったこと、イベントが欠けたこと。 */
export type PositionAction = { type: "position"; position: CurrentPosition } | { type: "idle" } | { type: "dropped" };

/** 覚えておく、追うのをやめたトレースの数。古いものから忘れる。 */
export const retiredLimit = 32;

export const initialPositionState: PositionState = { retired: [] };

/**
 * 強調する位置に、届いたイベントを1つ重ねた新しい状態を返す。変わらないときは同じ状態を返す。
 *
 * - 追うのは最も新しいトレースだけにする。まだ見ていないトレースの位置が届いたら、そちらに乗り換え、前のトレースは
 *   追うのをやめる（直前の送信の処理を見たいので。複数のトレースを行き来すると、前の位置とのつながりが意味をなさない）。
 *   追うのをやめたトレースの位置は無視する。
 * - 同じトレースで別のコンポーネントに移ったら、移る前のコンポーネントを previous に残す。同じコンポーネントの中で
 *   進んだときは、関数だけを替え、previous はそのままにする（どこから来たかを見せ続けるため）。
 * - イベントが欠けたあとの最初の位置では、previous を残さない（欠けたあいだに、どこを通ったか分からないため）。
 * - idle では強調を消す。追っているトレースは覚えておき、同じトレースの位置がまた届いたら強調し直す。
 */
export function reducePosition(state: PositionState, action: PositionAction): PositionState {
  if (action.type === "idle") {
    return state.current === undefined ? state : { traceId: state.traceId, retired: state.retired };
  }
  if (action.type === "dropped") {
    return state.current === undefined || state.interrupted ? state : { ...state, interrupted: true };
  }
  const { traceId, component, frame } = action.position;
  if (component === "" || state.retired.includes(traceId)) {
    return state;
  }
  const current = { component, function: frame?.function ?? "" };
  if (traceId !== state.traceId) {
    const retired =
      state.traceId === undefined ? state.retired : [state.traceId, ...state.retired].slice(0, retiredLimit);
    return { traceId, current, retired };
  }
  if (state.interrupted) {
    return { traceId, current, retired: state.retired };
  }
  const previous =
    state.current === undefined || state.current.component === component ? state.previous : state.current.component;
  return { ...state, current, previous };
}
