import { useCallback, useState } from "react";
import { useApi } from "../../api/ApiProvider";
import { useAction, useReloadable } from "../../api/loadable";
import { describeDiskError, describeRemoveError } from "./disk";
import { DiskView } from "./DiskView";
import { describeRemoved, type RemovalPlan } from "./removal";

const failure = (err: unknown) => describeDiskError("ディスクの使用量の取得", err);

/** ディスクの使用量の一覧のページ（docs/decisions/0036-dynamic-capabilities.md の「ディスク管理」、#843）。 */
export function DiskPage() {
  const { disk } = useApi();
  const [counting, setCounting] = useState(false);
  const [removing, setRemoving] = useState(false);
  const [removed, setRemoved] = useState<string>();
  const fetch = useCallback(
    (signal: AbortSignal) =>
      disk
        .getDiskUsage({}, { signal })
        .then((usage) => ({ usage }))
        // 止めた読み込みのあとには、次の読み込みが続いている。
        .finally(() => signal.aborted || setCounting(false)),
    [disk],
  );
  const { value, reload } = useReloadable(fetch, failure);
  const count = () => {
    setCounting(true);
    reload();
  };
  // 途中で失敗したときも、消えたものがあるので数え直す。
  const { error: removeError, act } = useAction(describeRemoveError, count);
  const remove = async (plan: RemovalPlan) => {
    setRemoving(true);
    setRemoved(undefined);
    const { ok } = await act("バージョンの削除", () => disk.removeDiskVersions({ removals: plan.removals }));
    setRemoved(ok ? describeRemoved(plan) : undefined);
    setRemoving(false);
  };
  return (
    <DiskView
      list={value}
      counting={counting}
      onCount={count}
      removing={removing}
      removeError={removeError}
      removed={removed}
      onRemove={(plan) => void remove(plan)}
    />
  );
}
