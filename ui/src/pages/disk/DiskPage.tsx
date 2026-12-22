import { useCallback, useState } from "react";
import { useApi } from "../../api/ApiProvider";
import { useReloadable } from "../../api/loadable";
import { describeDiskError } from "./disk";
import { DiskView } from "./DiskView";

const failure = (err: unknown) => describeDiskError("ディスクの使用量の取得", err);

/** ディスクの使用量の一覧のページ（docs/decisions/0036-dynamic-capabilities.md の「ディスク管理」、#843）。 */
export function DiskPage() {
  const { disk } = useApi();
  const [counting, setCounting] = useState(false);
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
  return (
    <DiskView
      list={value}
      counting={counting}
      onCount={() => {
        setCounting(true);
        reload();
      }}
    />
  );
}
