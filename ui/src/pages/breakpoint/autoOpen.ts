// 止まったところのコードを、読む画面に自動で開く順番の計算（画面を持たない部分）。

/** 自動で開くものの状態。止まりはキー（breakpoints.ts の stopKey）で表す。 */
export interface AutoOpenState {
  /** 自動で開いたか、自動では開かないと決めた止まり。止まっているコンポーネントをまだ読んでいなければ undefined。 */
  seen: ReadonlySet<string> | undefined;
  /** これからコードを開く止まり。スタックを読み終えると開く。asked は、ボタンを押して開くもの（自動で開くものは false）。 */
  opening: { stop: string; asked: boolean } | undefined;
}

export const initialAutoOpen: AutoOpenState = { seen: undefined, opening: undefined };

/** 読む画面の今のようす。 */
export interface ReadingNow {
  /** 今止まっているもの。止まった時刻の順。まだ読んでいなければ undefined。 */
  stops: readonly string[] | undefined;
  /** 止まったところのコードを、もう出しているか。 */
  showing: boolean;
  /** 文字を打っている途中かもしれないか（ソースの書き換え、フォームのあるタブ）。 */
  typing: boolean;
}

/**
 * 止まっているものか画面のようすが変わったあとの状態を返す。変わらなければ state をそのまま返す。
 *
 * - 読む画面を開く前から止まっていたものは開かない。読もうとして開いたステップを、別のコードで隠さないため。
 * - 開いたあとに止まったものを、止まった順に1つずつ開く。もう1つ出していれば、それが動き出すまで待つ。
 * - 文字を打っている途中に止まったものは開かない。打っている途中の文字が入らなくなるか、フォームの中身が消えるため。
 */
export function advanceAutoOpen(state: AutoOpenState, { stops, showing, typing }: ReadingNow): AutoOpenState {
  if (!stops) {
    return state;
  }
  if (!state.seen) {
    return { ...state, seen: new Set(stops) };
  }
  const { seen } = state;
  const keep = state.opening && stops.includes(state.opening.stop) && (state.opening.asked || !typing);
  const opening = keep ? state.opening : undefined;
  const fresh = stops.filter((s) => !seen.has(s));
  if (fresh.length > 0 && typing) {
    return { seen: new Set(stops), opening };
  }
  if (fresh.length > 0 && !showing && !opening) {
    return { seen: new Set([...seen, fresh[0]]), opening: { stop: fresh[0], asked: false } };
  }
  return opening === state.opening ? state : { ...state, opening };
}

/** 今止まっているものを、どれも自動では開かない。読んでいた場所に戻ったときと、別の場所かタブに移ったときに使う。 */
export function dismissStops(state: AutoOpenState, stops: readonly string[] | undefined): AutoOpenState {
  return { seen: stops ? new Set(stops) : state.seen, opening: undefined };
}
