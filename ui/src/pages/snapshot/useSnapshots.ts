import { useCallback, useEffect, useState } from "react";
import { useApi } from "../../api/ApiProvider";
import type { Snapshot } from "../../gen/ui/v1/ui_pb";
import { describeSnapshotError } from "./snapshots";

/** スナップショットの一覧の状態。並びはバックエンドのまま（取った時刻の新しいものから）。 */
export type SnapshotList =
  { state: "loading" } | { state: "failed"; message: string } | { state: "loaded"; snapshots: Snapshot[] };

/**
 * スナップショットの目録を ListSnapshots で読む。reload で読み直し、remove で DeleteSnapshot を呼んで読み直す。
 * removeError は最後に消せなかったときの文。
 */
export function useSnapshots() {
  const { snapshots } = useApi();
  const [list, setList] = useState<SnapshotList>({ state: "loading" });
  const [removeError, setRemoveError] = useState<string>();
  const [tick, setTick] = useState(0);

  const fetchList = useCallback(
    (signal: AbortSignal) =>
      snapshots.listSnapshots({}, { signal }).then(
        (res) => {
          if (!signal.aborted) {
            setList({ state: "loaded", snapshots: res.snapshots });
          }
        },
        (err: unknown) => {
          if (!signal.aborted) {
            setList({ state: "failed", message: describeSnapshotError("スナップショットの一覧の取得", err) });
          }
        },
      ),
    [snapshots],
  );

  useEffect(() => {
    const controller = new AbortController();
    void fetchList(controller.signal);
    return () => controller.abort();
  }, [fetchList, tick]);

  const reload = () => setTick((t) => t + 1);
  const remove = (id: string) => {
    setRemoveError(undefined);
    snapshots.deleteSnapshot({ id }).then(reload, (err: unknown) => {
      setRemoveError(describeSnapshotError(`スナップショット ${id} の削除`, err));
      reload();
    });
  };
  return { list, reload, remove, removeError };
}
