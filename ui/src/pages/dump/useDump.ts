import { useCallback } from "react";
import { type Loadable, useFetched } from "../../api/loadable";
import type { Frame, FrameValues } from "../../gen/common/v1/common_pb";
import type { SnapshotGoroutine } from "../../gen/ui/v1/ui_pb";
import type { DumpReader } from "./dumpReader";

/** ダンプの goroutine の一覧を読む。 */
export function useDumpGoroutines(reader: DumpReader): Loadable<{ goroutines: SnapshotGoroutine[] }> {
  const fetch = useCallback(
    (signal: AbortSignal) => reader.goroutines(signal).then((goroutines) => ({ goroutines })),
    [reader],
  );
  return useFetched(reader.key, fetch, (err) => reader.describeError("goroutine の一覧の取得", err));
}

/**
 * goroutine のスタックと値を読む。tick を変えると読み直す（ダンプを開き直したあと、値の参照を取り直すため）。
 */
export function useDumpStack(
  reader: DumpReader,
  goroutine: bigint,
  tick: number,
): Loadable<{ frames: Frame[]; values: FrameValues[] }> {
  const fetch = useCallback((signal: AbortSignal) => reader.stack(goroutine, signal), [reader, goroutine]);
  return useFetched(`${reader.key}\n${goroutine.toString()}\n${tick}`, fetch, (err) =>
    reader.describeError("スタックの取得", err),
  );
}
