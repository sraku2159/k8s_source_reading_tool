import { useCallback, useEffect, useState } from "react";
import { useApi } from "../../api/ApiProvider";
import type { FrameValues, Frame, Value } from "../../gen/common/v1/common_pb";
import type { SnapshotGoroutine } from "../../gen/ui/v1/ui_pb";
import type { LoadValue } from "../values/ValueTree";
import { describeDumpError, describeLoadValueError } from "./snapshotDump";

/** 読み込みの状態。T は読めたもの。 */
export type Fetched<T> = { state: "loading" } | { state: "failed"; message: string } | ({ state: "loaded" } & T);

/**
 * 読み込みの共通の形。key が変わったら読み直し、別の key の結果は使わない。fetch は signal で取り消せる。
 */
function useFetched<T>(key: string, fetch: (signal: AbortSignal) => Promise<T>, action: string): Fetched<T> {
  const [fetched, setFetched] = useState<{ key: string; state: Fetched<T> }>();
  useEffect(() => {
    const controller = new AbortController();
    fetch(controller.signal).then(
      (res) => {
        if (!controller.signal.aborted) {
          setFetched({ key, state: { state: "loaded", ...res } });
        }
      },
      (err: unknown) => {
        if (!controller.signal.aborted) {
          setFetched({ key, state: { state: "failed", message: describeDumpError(action, err) } });
        }
      },
    );
    return () => controller.abort();
  }, [key, fetch, action]);
  return fetched?.key === key ? fetched.state : { state: "loading" };
}

/** スナップショット snapshotId の component のダンプの goroutine の一覧を ListSnapshotGoroutines で読む。 */
export function useSnapshotGoroutines(
  snapshotId: string,
  component: string,
): Fetched<{ goroutines: SnapshotGoroutine[] }> {
  const { snapshots } = useApi();
  const fetch = useCallback(
    (signal: AbortSignal) =>
      snapshots
        .listSnapshotGoroutines({ snapshotId, component }, { signal })
        .then((res) => ({ goroutines: res.goroutines })),
    [snapshots, snapshotId, component],
  );
  return useFetched(`${snapshotId}\n${component}`, fetch, "goroutine の一覧の取得");
}

/**
 * goroutine のスタックと値を GetSnapshotStack で読む。tick を変えると読み直す（ダンプを開き直したあと、
 * 値の参照を取り直すため）。
 */
export function useSnapshotStack(
  snapshotId: string,
  component: string,
  goroutine: bigint,
  tick: number,
): Fetched<{ frames: Frame[]; values: FrameValues[] }> {
  const { snapshots } = useApi();
  const fetch = useCallback(
    (signal: AbortSignal) =>
      snapshots
        .getSnapshotStack({ snapshotId, component, goroutine }, { signal })
        .then((res) => ({ frames: res.frames, values: res.values })),
    [snapshots, snapshotId, component, goroutine],
  );
  return useFetched(`${snapshotId}\n${component}\n${goroutine.toString()}\n${tick}`, fetch, "スタックの取得");
}

/** ダンプの中の値の中身を LoadSnapshotValue で読む関数。読めなかったときは、表示する文を持つ Error で reject する。 */
export function useLoadSnapshotValue(snapshotId: string, component: string): LoadValue {
  const { snapshots } = useApi();
  return useCallback(
    (ref: string): Promise<Value> =>
      snapshots.loadSnapshotValue({ snapshotId, component, ref }).then(
        (res) => {
          if (!res.value) {
            throw new Error("中身を読めませんでした（空の応答）");
          }
          return res.value;
        },
        (err: unknown) => {
          throw new Error(describeLoadValueError(err));
        },
      ),
    [snapshots, snapshotId, component],
  );
}
