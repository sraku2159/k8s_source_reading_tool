import { useEffect, useReducer } from "react";
import { useEvents } from "../../api/ApiProvider";
import { initialPositionState, reducePosition, type PositionState } from "./currentPosition";

/** 位置のイベントがこの長さ届かなければ、処理が終わったとみなして強調を消す。 */
export const defaultIdleMs = 10_000;

/**
 * 処理が今通っている位置を、current-position のイベントから返す。最後の位置から idleMs のあいだ次の位置が
 * 届かなければ、強調を消す。
 */
export function useCurrentPosition(idleMs: number = defaultIdleMs): PositionState {
  const [state, dispatch] = useReducer(reducePosition, initialPositionState);
  useEvents("current-position", (position) => dispatch({ type: "position", position }));
  const { current } = state;
  useEffect(() => {
    if (current === undefined) {
      return;
    }
    // current は位置が届くたびに新しい値になるので、届くたびに待ち直す。
    const timer = setTimeout(() => dispatch({ type: "idle" }), idleMs);
    return () => clearTimeout(timer);
  }, [current, idleMs]);
  return state;
}
