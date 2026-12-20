import { useCallback } from "react";
import { useApi } from "../../api/ApiProvider";
import { useAction, useReloadable, type Loadable } from "../../api/loadable";
import type { Snapshot } from "../../gen/ui/v1/ui_pb";
import { describeSnapshotError } from "./snapshots";

/** スナップショットの一覧の状態。並びはバックエンドのまま（取った時刻の新しいものから）。 */
export type SnapshotList = Loadable<{ snapshots: Snapshot[] }>;

const listFailure = (err: unknown) => describeSnapshotError("スナップショットの一覧の取得", err);

/**
 * スナップショットの目録を ListSnapshots で読む。goalId があれば、そのゴールのスナップショットだけを読む。reload で読み直し、
 * remove で DeleteSnapshot を呼んで読み直す（消したスナップショットは、持っているゴールからも外れる）。removeError は最後に
 * 消せなかったときの文。
 */
export function useSnapshots(goalId = "") {
  const { snapshots } = useApi();
  const fetch = useCallback(
    (signal: AbortSignal) =>
      snapshots.listSnapshots({ goalId }, { signal }).then((res) => ({ snapshots: res.snapshots })),
    [snapshots, goalId],
  );
  const { value: list, reload } = useReloadable(fetch, listFailure);
  const { error: removeError, act } = useAction(describeSnapshotError, reload);
  const remove = (id: string) => {
    void act(`スナップショット ${id} の削除`, () => snapshots.deleteSnapshot({ id }));
  };
  return { list, reload, remove, removeError };
}
