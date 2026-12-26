import { Alert, Anchor, Text } from "@mantine/core";
import { useCallback } from "react";
import { Link } from "react-router";
import { useApi, useEvents } from "../../api/ApiProvider";
import { useReloadable } from "../../api/loadable";
import { describeBuildSpace, describeDiskError } from "./disk";
import { FailureText } from "../../ui/FailureAlert";

const failure = (err: unknown) => describeDiskError("ディスクの空きの取得", err);

/**
 * クラスタを起動する前に出す、ディスクの空きと、新しいバージョンのビルドに使う見込み（docs/decisions/0036-dynamic-capabilities.md
 * の「ディスク管理」の2）。足りないときは警告にするが、起動は止めない。クラスタの操作の手順が進むたびに読み直す。
 */
export function BuildSpaceNotice() {
  const { disk } = useApi();
  const fetch = useCallback(
    (signal: AbortSignal) => disk.getBuildSpace({}, { signal }).then((build) => ({ build })),
    [disk],
  );
  const { value, reload } = useReloadable(fetch, failure);
  useEvents("cluster-progress", (p) => {
    if (p.status !== "started") {
      reload();
    }
  });
  if (value.state === "failed") {
    return (
      <Text component="div" size="sm" c="dimmed">
        <FailureText failure={value.failure} />
      </Text>
    );
  }
  if (value.state === "loading" || !value.build.space) {
    return null;
  }
  const { text, shortage } = describeBuildSpace(value.build);
  const link = (
    <Anchor component={Link} to="/disk" viewTransition inherit>
      ディスクの使用量を見る
    </Anchor>
  );
  if (shortage === undefined) {
    return (
      <Text size="sm" c="dimmed" aria-label="ディスクの空き" maw={640}>
        {text} {link}
      </Text>
    );
  }
  return (
    <Alert color="warning" title="ディスクの空きが足りないかもしれません">
      {text}
      {shortage}起動はできますが、新しいバージョンではビルドが途中で失敗することがあります。 {link}
    </Alert>
  );
}
