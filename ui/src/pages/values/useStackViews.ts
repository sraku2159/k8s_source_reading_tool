import { useState } from "react";
import { emptyStackView, rememberView, type StackView } from "./stackView";

/** 1つのスタックの見方と、それを変える関数。 */
export interface StackViewControls {
  view: StackView;
  update: (change: (view: StackView) => StackView) => void;
}

/** スタックごとの見方。key は、値の参照が使える範囲（トレースのステップ、1回の止まり、スタックの1回の読み込み）ごとに変える。 */
export interface StackViews {
  of: (key: string) => StackViewControls;
}

/** スタックごとの見方を持つ。使う部品（横のパネルのタブなど）より外で呼ぶと、その部品を出し直しても残る。 */
export function useStackViews(): StackViews {
  const [views, setViews] = useState<ReadonlyMap<string, StackView>>(new Map());
  return {
    of: (key) => ({
      view: views.get(key) ?? emptyStackView,
      update: (change) => setViews((all) => rememberView(all, key, change(all.get(key) ?? emptyStackView))),
    }),
  };
}
