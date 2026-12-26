import type { ProbeChange } from "../../gen/ui/v1/ui_pb";
import { missingValueItems, unplacedItem, type MissingValueItem, type UnplacedItem } from "../trace/unplacedProbes";

/** 変更は持ったが、記録の途中のトレースに反映できなかったものの説明。 */
export interface ChangeNote {
  /** 観測しなくなった定義と理由。 */
  unplaced: UnplacedItem[];
  /** 取り出さなくなった値と理由。 */
  missing: MissingValueItem[];
  /** 定義と値のほかに、反映できなかったものがあるか（取り付けの失敗など）。 */
  otherFailure: boolean;
  /** 元のエラーの文。 */
  detail: string;
}

/** 変更の結果から、画面に出す説明を作る。すべて反映したか、記録していなければ undefined。 */
export function changeNote(change: ProbeChange | undefined): ChangeNote | undefined {
  if (!change || change.notApplied === "") {
    return undefined;
  }
  // 1つの定義の元のエラーは、まとめた元のエラー（detail）に入っているので、定義ごとには出さない。
  const unplaced = change.unplaced.map((p) => ({ ...unplacedItem(p), detail: "" }));
  const missing = missingValueItems(change.missingValues);
  return {
    unplaced,
    missing,
    otherFailure: change.otherFailure || (unplaced.length === 0 && missing.length === 0),
    detail: change.notApplied,
  };
}
