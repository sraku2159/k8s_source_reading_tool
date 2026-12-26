import { useState } from "react";
import { useApi } from "../../api/ApiProvider";
import type { Snapshot } from "../../gen/ui/v1/ui_pb";
import { describeSnapshotError } from "./snapshots";
import { plainNotice, type FailureNotice } from "../../api/failure";

/** スナップショットを取る操作の状態。taken は取れたもので、traceId はマークを足したトレース（記録していなければ空）。 */
export type TakeState =
  | { state: "idle" }
  | { state: "taking" }
  | { state: "taken"; snapshot: Snapshot; traceId: string }
  | { state: "failed"; failure: FailureNotice };

/**
 * TakeSnapshot を呼ぶ。goalId があれば、取ったスナップショットをそのゴールに足す。取れたら（失敗しても）onDone を呼ぶ
 * （一覧やトレースを取り直すため）。
 */
export function useTakeSnapshot(onDone?: () => void, goalId = "") {
  const { snapshots } = useApi();
  const [take, setTake] = useState<TakeState>({ state: "idle" });
  const run = () => {
    setTake({ state: "taking" });
    snapshots.takeSnapshot({ goalId }).then(
      (res) => {
        if (res.snapshot) {
          setTake({ state: "taken", snapshot: res.snapshot, traceId: res.traceId });
        } else {
          setTake({
            state: "failed",
            failure: plainNotice("スナップショットの取得に失敗しました。応答にスナップショットがありません。"),
          });
        }
        onDone?.();
      },
      (err: unknown) => {
        setTake({ state: "failed", failure: describeSnapshotError("スナップショットの取得", err) });
        onDone?.();
      },
    );
  };
  return { take, run };
}
