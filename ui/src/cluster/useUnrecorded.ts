import { useCallback, useState } from "react";
import { useEvents } from "../api/ApiProvider";
import type { ClusterProgress } from "../gen/ui/v1/ui_pb";

/** 起動の記録の失敗を知らせる手順の名前（usecase.StepRecord）。 */
const recordStep = "record";

/** 起動を記録できなかったことの知らせ。target は記録できなかったコンポーネントで、空ならどれも記録していない。 */
export type Unrecorded = Pick<ClusterProgress, "target" | "error">;

/** 手順の進み具合 p が、起動を記録できなかったことの知らせか。起動の手順ではないので、手順の表示とは別に出す。 */
export function isUnrecorded(p: ClusterProgress): boolean {
  return p.step === recordStep;
}

/** 起動を記録できなかったコンポーネントを1行で表す。理由（p.error）は元のエラーの文なので、分けて出す（ErrorDetail）。 */
export function describeUnrecorded(p: Unrecorded): string {
  return p.target ? `${p.target} の起動を記録できませんでした。` : "どのコンポーネントの起動も記録できませんでした。";
}

/** 起動を記録できなかったことの知らせを、届いた順に集める。clear は、次の操作の前に空にする。 */
export function useUnrecorded(): { unrecorded: readonly Unrecorded[]; clear: () => void } {
  const [unrecorded, setUnrecorded] = useState<readonly Unrecorded[]>([]);
  useEvents("cluster-progress", (p) => {
    if (isUnrecorded(p)) {
      setUnrecorded((before) => [...before, p]);
    }
  });
  const clear = useCallback(() => setUnrecorded([]), []);
  return { unrecorded, clear };
}
