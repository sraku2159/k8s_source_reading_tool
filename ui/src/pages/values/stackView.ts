import type { FrameValues, Value } from "../../gen/common/v1/common_pb";
import { hasFrameContent } from "../trace/stepValues";

/*
 * 変数の入ったスタックの見方（選んだ関数、開いた変数、説明を出した行、あとから読んだ中身）。部品の外に持つので、横のパネルの
 * 幅を変えても、タブを移って戻っても残る。React に依存しない純粋な関数だけを置く。
 */

/** 1つのスタックの見方。どれも行のパス（rowPath）で引く。値の参照（Value.ref）は
 * スタックを読み直すと変わるので、あとから読んだ中身も参照でなくパスで覚える。 */
export interface StackView {
  /** 選んだフレームの番号。まだ選んでいなければ undefined（initialFrame のフレームを出す）。 */
  frame?: number;
  /** 子の値を出している行。 */
  opened: ReadonlySet<string>;
  /** 値の全文や型などの説明を出している行。 */
  described: ReadonlySet<string>;
  /** あとから読んだ中身。 */
  loaded: ReadonlyMap<string, Value>;
}

export const emptyStackView: StackView = { opened: new Set(), described: new Set(), loaded: new Map() };

/** 行のパス。親の行（いちばん上はフレームとまとまり）のパスに、並びの番号を足す。同じ名前の変数があっても重ならない。 */
export function rowPath(parent: string, index: number): string {
  return `${parent}/${index}`;
}

export function withFrame(view: StackView, frame: number): StackView {
  return { ...view, frame };
}

function toggled(set: ReadonlySet<string>, path: string): ReadonlySet<string> {
  const next = new Set(set);
  if (!next.delete(path)) {
    next.add(path);
  }
  return next;
}

/** 行の子の値を開くか閉じる。 */
export function toggleOpened(view: StackView, path: string): StackView {
  return { ...view, opened: toggled(view.opened, path) };
}

/** 行の説明を出すか閉じる。 */
export function toggleDescribed(view: StackView, path: string): StackView {
  return { ...view, described: toggled(view.described, path) };
}

/** 行の中身 value を読めたので、覚えて、その行を開く。 */
export function withLoaded(view: StackView, path: string, value: Value): StackView {
  return {
    ...view,
    opened: new Set([...view.opened, path]),
    loaded: new Map([...view.loaded, [path, value]]),
  };
}

/** 行の値。中身をあとから読んでいれば、読んだ値。 */
export function loadedValue(view: StackView, path: string, value: Value): Value {
  return view.loaded.get(path) ?? value;
}

/** まだ選んでいないときに出すフレーム。変数のあるいちばん上のフレームで、どれにもなければいちばん上のフレーム。 */
export function initialFrame(values: readonly FrameValues[]): number {
  return Math.max(0, values.findIndex(hasFrameContent));
}

/** 見方を覚えておくスタックの数。 */
export const rememberedStacks = 30;

/**
 * スタック key の見方を覚える。最後に変えたものを後ろに置き、rememberedStacks を超えたら古いものから忘れる
 * （読んだ中身が大きいことがあるため）。
 */
export function rememberView(
  views: ReadonlyMap<string, StackView>,
  key: string,
  view: StackView,
): ReadonlyMap<string, StackView> {
  const kept = [...views].filter(([k]) => k !== key).slice(1 - rememberedStacks);
  return new Map([...kept, [key, view]]);
}
