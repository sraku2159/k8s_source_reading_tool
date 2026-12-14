import { useState } from "react";
import { useSearchParams } from "react-router";
import {
  backDefinition,
  currentDefinition,
  definitionParam,
  emptyHistory,
  forwardDefinition,
  openDefinition,
  parseDefinition,
  syncHistory,
  withDefinition,
  type DefinitionHistory,
  type DefinitionLocation,
} from "./definitionView";

/** 「定義」タブの履歴と、それを動かす操作。 */
export interface DefinitionHistoryControls {
  history: DefinitionHistory;
  /** 今開いている定義。何も開いていなければ undefined。 */
  current: DefinitionLocation | undefined;
  /** location を開き、「定義」タブに切り替える。 */
  open: (location: DefinitionLocation) => void;
  back: () => void;
  forward: () => void;
}

/**
 * ステップ stepId の読む画面の「定義」タブの履歴。今の位置は URL のクエリ（def）に持ち、ブラウザで戻ったときと
 * 読み直したときも同じ定義を開く。前へと次へで動ける履歴はこの部品の中に持ち、別のステップに移ったら空にする。
 * タブを切り替えても消えないよう、タブの外（読む画面の本体）で使う。
 */
export function useDefinitionHistory(stepId: string): DefinitionHistoryControls {
  const [params, setParams] = useSearchParams();
  const [stored, setStored] = useState<{ stepId: string; history: DefinitionHistory }>({
    stepId,
    history: emptyHistory,
  });
  // 履歴の今の位置は URL に合わせる（ブラウザで戻ったときと、URL を開いたとき）。
  const base = stored.stepId === stepId ? stored.history : emptyHistory;
  const history = syncHistory(base, parseDefinition(params.get(definitionParam)));

  const go = (next: DefinitionHistory, switchTab: boolean) => {
    setStored({ stepId, history: next });
    setParams((p) => withDefinition(p, currentDefinition(next), switchTab ? "definition" : undefined));
  };
  return {
    history,
    current: currentDefinition(history),
    open: (location) => go(openDefinition(history, location), true),
    back: () => go(backDefinition(history), false),
    forward: () => go(forwardDefinition(history), false),
  };
}
