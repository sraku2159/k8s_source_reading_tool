import { timestampMs, type Timestamp } from "@bufbuild/protobuf/wkt";
import { useEffect, useReducer } from "react";
import { useDropped, useEvents } from "../../api/ApiProvider";
import { initialPositionState, reducePosition, type PositionAction, type PositionState } from "./currentPosition";
import {
  advance,
  enqueue,
  initialPacedState,
  nextDue,
  paceSummary,
  type PacedState,
  type PaceSummary,
  type PacingOptions,
} from "./pacing";

/**
 * 強調の出し方のデフォルト。
 *
 * - idleMs: 位置のイベントがこの長さ届かなければ、処理が終わったとみなして強調を消す。
 * - dwellMs: 1つの強調を少なくとも残す長さ。線の上を点が1回ストリームきる長さ（デザイントークンの motion.flowDot の
 *   1.8s）にそろえ、点が線の端から端まで流れるのを見てから次へ進むようにする。
 * - maxWaiting: 並べておく位置の数の上限。1.8 秒ずつ出すので、表示の遅れは長くても約 54 秒になる。
 */
export const defaultPacing: PacingOptions = { idleMs: 10_000, dwellMs: 1_800, maxWaiting: 30 };

/** 全体図に出す処理の位置。position は今出している強調、pace は強調が処理にどれだけ遅れているか。 */
export interface DisplayedPosition {
  position: PositionState;
  pace: PaceSummary;
}

/** 処理の位置そのもの（truth）と、それを順に出すための待ち行列（paced）。 */
export interface DisplayState {
  truth: PositionState;
  paced: PacedState;
}

/** 位置のイベント・しばらく届かなかったこと・イベントが欠けたこと・待ち時間が過ぎたことに、そのときの時刻 now（ms）を添えたもの。 */
export type DisplayAction = (PositionAction | { type: "tick" }) & { now: number };

export const initialDisplayState: DisplayState = { truth: initialPositionState, paced: initialPacedState };

/**
 * 届いたことを1つ重ねた新しい状態を返す。位置のイベントと idle は処理の位置そのものを進め（reducePosition）、
 * 位置が変わったら待ち行列に並べる（enqueue）。dropped は強調を変えないので並べない。tick は待ち行列の先頭を出せるなら
 * 出す（advance）。
 */
export function reduceDisplay(state: DisplayState, action: DisplayAction, options: PacingOptions): DisplayState {
  if (action.type === "tick") {
    const paced = advance(state.paced, action.now, options);
    return paced === state.paced ? state : { ...state, paced };
  }
  const truth = reducePosition(state.truth, action);
  if (action.type === "dropped") {
    return truth === state.truth ? state : { ...state, truth };
  }
  return truth === state.truth ? state : { truth, paced: enqueue(state.paced, truth, action.now, options) };
}

/**
 * time に起きたイベントが、now（ms）の時点で maxAgeMs より古いか。時刻のないイベントは古いとみなさない。
 *
 * ページを読み込むと、イベントのストリームはバックエンドが覚えている最も古いイベントから届く（api/ui/v1 の
 * WatchEventsRequest.after が空のとき）。その中の前の記録の位置で強調しないよう、強調を消すまでの長さより古い位置は
 * 捨てる。
 */
export function isStale(time: Timestamp | undefined, now: number, maxAgeMs: number): boolean {
  return time !== undefined && now - timestampMs(time) > maxAgeMs;
}

/**
 * 処理が今通っている位置を、current-position のイベントから返す。強調は少なくとも dwellMs 残し、そのあいだに届いた
 * 位置は順に出す。最後の位置から idleMs のあいだ次の位置が届かなければ、強調を消す。idleMs より前に起きた位置は無視する。
 */
export function useCurrentPosition(pacing: Partial<PacingOptions> = {}): DisplayedPosition {
  const options: PacingOptions = { ...defaultPacing, ...pacing };
  const { idleMs } = options;
  const [state, dispatch] = useReducer(
    (s: DisplayState, a: DisplayAction) => reduceDisplay(s, a, options),
    initialDisplayState,
  );
  useEvents("current-position", (position, event) => {
    const now = Date.now();
    if (!isStale(event.time, now, idleMs)) {
      dispatch({ type: "position", position, now });
    }
  });
  useDropped(() => dispatch({ type: "dropped", now: Date.now() }));
  const { current } = state.truth;
  useEffect(() => {
    if (current === undefined) {
      return;
    }
    // current は位置が届くたびに新しい値になるので、届くたびに待ち直す。
    const timer = setTimeout(() => dispatch({ type: "idle", now: Date.now() }), idleMs);
    return () => clearTimeout(timer);
  }, [current, idleMs]);
  const due = nextDue(state.paced, options);
  useEffect(() => {
    if (due === undefined) {
      return;
    }
    // タイマーが少し早く来ても先頭を出せるよう、時刻は due より前にしない（出せないと due が変わらず、待ち直さないため）。
    const timer = setTimeout(
      () => dispatch({ type: "tick", now: Math.max(Date.now(), due) }),
      Math.max(0, due - Date.now()),
    );
    return () => clearTimeout(timer);
  }, [due]);
  return { position: state.paced.shown, pace: paceSummary(state.paced) };
}
