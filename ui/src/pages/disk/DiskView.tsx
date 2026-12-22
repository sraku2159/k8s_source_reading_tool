import { Alert, Button, Group, Paper, Progress, Stack, Text, Title } from "@mantine/core";
import type { Loadable } from "../../api/loadable";
import type { GetDiskUsageResponse } from "../../gen/ui/v1/ui_pb";
import { Glyph } from "../../ui/Glyph";
import { actionIcons } from "../../ui/icons";
import { Loading } from "../component/Loading";
import { formatBytes } from "../snapshot/snapshots";
import { formatDateTime } from "../trace/traceView";
import { usedPercent } from "./disk";
import { DiskOthersTable, DiskVersionsTable } from "./DiskTables";

/** ディスクの使用量の一覧のページの中身。counting は、数え直している途中か。 */
export function DiskView({
  list,
  counting,
  onCount,
}: {
  list: Loadable<{ usage: GetDiskUsageResponse }>;
  counting: boolean;
  onCount: () => void;
}) {
  return (
    <Stack component="section" gap="lg">
      <Group justify="space-between" align="flex-start">
        <Stack gap={4} flex="1 1 24rem">
          <Title order={1} size="h2">
            ディスク
          </Title>
          <Text size="sm" c="dimmed">
            取り出したソースとビルドのキャッシュは、起動したバージョンごとに増えます。どのバージョンがどれだけ使っているかと、いま何に使っているかを出します。
            コンテナの中だけにあるもの（etcd のデータ、動かしているバイナリ、etcd
            のビルドで取ってきた依存）は、スナップショットのほかは数えていません。
          </Text>
        </Stack>
        <Stack gap={4} align="flex-end">
          <Button
            size="xs"
            variant="default"
            leftSection={<Glyph icon={actionIcons.reload} />}
            loading={counting}
            onClick={onCount}
          >
            数え直す
          </Button>
          <Text size="xs" c="dimmed">
            数えるだけで、何も消しません。
          </Text>
        </Stack>
      </Group>
      <DiskUsage list={list} />
    </Stack>
  );
}

function DiskUsage({ list }: { list: Loadable<{ usage: GetDiskUsageResponse }> }) {
  switch (list.state) {
    case "loading":
      return <Loading>大きさを数えています。バージョンが多いと、時間がかかることがあります</Loading>;
    case "failed":
      return <Alert color="danger">{list.message}</Alert>;
    case "loaded":
      return (
        <>
          <SpaceSummary usage={list.usage} />
          {list.usage.snapshotsError ? (
            <Alert color="warning" title="スナップショットの大きさを数えられませんでした">
              下の合計にスナップショットは入っていません。理由: {list.usage.snapshotsError}
            </Alert>
          ) : null}
          <DiskVersionsTable versions={list.usage.versions} componentsKnown={list.usage.componentsKnown} />
          <DiskOthersTable entries={list.usage.others} />
        </>
      );
  }
}

/** ディスクの空きと、このツールが使っている大きさ。 */
function SpaceSummary({ usage }: { usage: GetDiskUsageResponse }) {
  const total = usage.space?.totalBytes ?? 0n;
  const free = usage.space?.freeBytes ?? 0n;
  return (
    <Paper withBorder p="sm" radius="sm" component="section" aria-label="ディスクの空き">
      <Stack gap="xs">
        <Text size="sm">
          空き <strong>{formatBytes(free)}</strong> / 全体 {formatBytes(total)}
        </Text>
        <Progress value={usedPercent(total, free)} aria-label="ディスクの使用率" />
        <Text size="sm">
          下に出したものの合計は <strong>{formatBytes(usage.usedBytes)}</strong> です。
        </Text>
        <Text size="xs" c="dimmed">
          <time>{formatDateTime(usage.measuredAt)}</time>{" "}
          に数えました。空きと全体は、コンテナから見えるディスクの大きさです。
        </Text>
      </Stack>
    </Paper>
  );
}
