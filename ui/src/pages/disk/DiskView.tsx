import { Alert, Button, Group, Paper, Progress, Stack, Text, Title } from "@mantine/core";
import { useState } from "react";
import type { Loadable } from "../../api/loadable";
import type { DiskVersion, GetDiskUsageResponse } from "../../gen/ui/v1/ui_pb";
import { ErrorDetail } from "../../ui/ErrorDetail";
import { Glyph } from "../../ui/Glyph";
import { actionIcons } from "../../ui/icons";
import { Loading } from "../../ui/Loading";
import { formatBytes } from "../../api/bytes";
import { formatDateTime } from "../../api/timestamp";
import { usedPercent } from "./disk";
import { versionKey, type RemovalPlan } from "./removal";
import { RemovalPanel } from "./RemovalPanel";
import { DiskOthersTable, DiskVersionsTable } from "./DiskTables";
import { FailureAlert } from "../../ui/FailureAlert";
import { UnreadableNotice } from "../../ui/UnreadableNotice";
import type { FailureNotice } from "../../api/failure";

/** ディスクの使用量の一覧のページの中身。counting は、数え直している途中か。 */
export function DiskView({
  list,
  counting,
  onCount,
  ...removal
}: {
  list: Loadable<{ usage: GetDiskUsageResponse }>;
  counting: boolean;
  onCount: () => void;
} & RemovalProps) {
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
            数えるだけで、何も消しません。消すのは下の表からです。
          </Text>
        </Stack>
      </Group>
      <DiskUsage list={list} {...removal} />
    </Stack>
  );
}

/** 選んだバージョンを消す操作。removing は、消している途中か。removed は、消したあとの通知。 */
interface RemovalProps {
  removing: boolean;
  removed?: string;
  removeError?: FailureNotice;
  onRemove: (plan: RemovalPlan) => void;
}

/** バージョンごとの表と、選んだものを消すと消えるもの。 */
function Versions({ usage, removing, removed, removeError, onRemove }: { usage: GetDiskUsageResponse } & RemovalProps) {
  const [selected, setSelected] = useState<ReadonlySet<string>>(new Set());
  const [withSource, setWithSource] = useState(false);
  const select = (v: DiskVersion, on: boolean) =>
    setSelected((prev) => {
      const next = new Set(prev);
      if (on) {
        next.add(versionKey(v));
      } else {
        next.delete(versionKey(v));
      }
      return next;
    });
  return (
    <DiskVersionsTable
      versions={usage.versions}
      componentsKnown={usage.componentsKnown}
      selected={selected}
      onSelect={select}
    >
      <RemovalPanel
        versions={usage.versions}
        selected={selected}
        withSource={withSource}
        removing={removing}
        done={removed}
        error={removeError}
        onWithSource={setWithSource}
        onRemove={(plan) => {
          setSelected(new Set());
          setWithSource(false);
          onRemove(plan);
        }}
      />
    </DiskVersionsTable>
  );
}

function DiskUsage({ list, ...removal }: { list: Loadable<{ usage: GetDiskUsageResponse }> } & RemovalProps) {
  switch (list.state) {
    case "loading":
      return <Loading>大きさを数えています。バージョンが多いと、時間がかかることがあります</Loading>;
    case "failed":
      return <FailureAlert failure={list.failure} />;
    case "loaded":
      return (
        <>
          <SpaceSummary usage={list.usage} />
          {list.usage.snapshotsError ? (
            <Alert color="warning" title="スナップショットの大きさを数えられませんでした">
              下の合計にスナップショットは入っていません。
              <ErrorDetail text={list.usage.snapshotsError} />
            </Alert>
          ) : null}
          <UnreadableNotice items={list.usage.unreadable} />
          <Versions usage={list.usage} {...removal} />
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
