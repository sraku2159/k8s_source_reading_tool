import { useMemo } from "react";
import { useApi } from "../../api/ApiProvider";
import { type DumpReader, loadedValue } from "../dump/dumpReader";
import { describeDumpError } from "./snapshotDump";

/** スナップショット snapshotId の component のダンプを、SnapshotService で読む DumpReader。 */
export function useSnapshotDumpReader(snapshotId: string, component: string): DumpReader {
  const { snapshots } = useApi();
  return useMemo(
    () => ({
      key: `${snapshotId}\n${component}`,
      component,
      goroutines: (signal) =>
        snapshots.listSnapshotGoroutines({ snapshotId, component }, { signal }).then((res) => res.goroutines),
      stack: (goroutine, signal) =>
        snapshots
          .getSnapshotStack({ snapshotId, component, goroutine }, { signal })
          .then((res) => ({ frames: res.frames, values: res.values })),
      loadValue: (ref) => loadedValue(snapshots.loadSnapshotValue({ snapshotId, component, ref }), describeDumpError),
      describeError: describeDumpError,
    }),
    [snapshots, snapshotId, component],
  );
}
