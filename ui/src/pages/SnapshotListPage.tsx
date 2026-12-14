import { Alert, Anchor, Code, Group, Paper, Stack, Table, Text, Title } from "@mantine/core";
import { Link } from "react-router";
import type { Snapshot } from "../gen/ui/v1/ui_pb";
import { CaptureList } from "./capture/CaptureList";
import { Loading } from "./component/Loading";
import { LabeledValue } from "./snapshot/LabeledValue";
import { formatBytes, formatPaused, snapshotAnchor, totalSize } from "./snapshot/snapshots";
import { snapshotDumpUrl } from "./snapshot/snapshotDump";
import { RemoveButton } from "./snapshot/RemoveButton";
import { TakeSnapshot } from "./snapshot/TakeSnapshot";
import { useSnapshots } from "./snapshot/useSnapshots";
import { formatDateTime } from "./trace/traceView";

/**
 * スナップショット（すべてのコンポーネントの同じ瞬間のコアダンプ）を取り、一覧し、消すページ。
 * ダンプはコンポーネントのコンテナに置かれ、ここには目録だけを出す（docs/decisions/0011-snapshot-storage.md）。
 * ダンプにはプロセスのメモリの中身（鍵やトークンを含む）が入るので、要らなくなったら消せるようにする。
 */
export function SnapshotListPage() {
  const { list, reload, remove, removeError } = useSnapshots();
  return (
    <Stack component="section" gap="md">
      <Title order={1} size="h2">
        スナップショット
      </Title>
      <Paper withBorder p="sm" radius="sm">
        <Stack gap="xs">
          <Text size="sm" c="dimmed">
            すべてのコンポーネントを短く止めて、同じ瞬間のスナップショットを取ります。記録の途中に取ると、そのトレースにスナップショットのマークが付きます。
          </Text>
          <TakeSnapshot onDone={reload} />
        </Stack>
      </Paper>
      {removeError ? (
        <Alert color="danger" aria-label="削除の失敗">
          {removeError}
        </Alert>
      ) : null}
      <SnapshotListView list={list} onRemove={remove} />
      <CaptureList />
    </Stack>
  );
}

function SnapshotListView({
  list,
  onRemove,
}: {
  list: ReturnType<typeof useSnapshots>["list"];
  onRemove: (id: string) => void;
}) {
  switch (list.state) {
    case "loading":
      return <Loading>スナップショットの一覧を取得中</Loading>;
    case "failed":
      return <Alert color="danger">{list.message}</Alert>;
    case "loaded":
      if (list.snapshots.length === 0) {
        return (
          <Text size="sm">
            スナップショットはまだありません。コンポーネントごとのコンテナを使わずに起動しているときは、スナップショットを取れないので、一覧は空のままです。
          </Text>
        );
      }
      return (
        <Stack component="ol" aria-label="スナップショット" gap="xs" m={0} p={0} style={{ listStyle: "none" }}>
          {list.snapshots.map((s) => (
            <SnapshotItem key={s.id} snapshot={s} onRemove={() => onRemove(s.id)} />
          ))}
        </Stack>
      );
  }
}

function SnapshotItem({ snapshot, onRemove }: { snapshot: Snapshot; onRemove: () => void }) {
  const total = totalSize(snapshot);
  return (
    <Paper
      component="li"
      id={snapshotAnchor(snapshot.id)}
      aria-label={`スナップショット ${snapshot.id}`}
      withBorder
      p="sm"
      radius="sm"
    >
      <Stack gap="xs">
        <Group justify="space-between" gap="xs">
          <Group gap="sm">
            <Code fw={600}>{snapshot.id}</Code>
            <Text size="sm" c="dimmed">
              <time>{formatDateTime(snapshot.takenAt)}</time>
            </Text>
          </Group>
          <RemoveButton
            confirm={`スナップショット ${snapshot.id} のダンプを、各コンポーネントのコンテナから消します（トレースは残ります）。`}
            onRemove={onRemove}
          />
        </Group>
        <Group gap="lg">
          <LabeledValue label="止めた時間">{formatPaused(snapshot.paused)}</LabeledValue>
          <LabeledValue label="ディスクの使用量">
            {formatBytes(total.diskUsage)}（ファイルの大きさ {formatBytes(total.size)}）
          </LabeledValue>
        </Group>
        {snapshot.dumps.length > 0 ? <DumpTable snapshotId={snapshot.id} dumps={snapshot.dumps} /> : null}
      </Stack>
    </Paper>
  );
}

/** スナップショットに入っている、コンポーネントごとのダンプの表。 */
function DumpTable({ snapshotId, dumps }: { snapshotId: string; dumps: Snapshot["dumps"] }) {
  return (
    <Table.ScrollContainer minWidth={520}>
      <Table aria-label="ダンプ" striped highlightOnHover>
        <Table.Thead>
          <Table.Tr>
            <Table.Th scope="col">コンポーネント</Table.Th>
            <Table.Th scope="col">PID</Table.Th>
            <Table.Th scope="col">ディスクの使用量</Table.Th>
            <Table.Th scope="col">ファイルの大きさ</Table.Th>
            <Table.Th scope="col">goroutine</Table.Th>
          </Table.Tr>
        </Table.Thead>
        <Table.Tbody>
          {dumps.map((d) => (
            <Table.Tr key={d.component}>
              <Table.Th scope="row" ff="monospace" fw={500}>
                {d.component}
              </Table.Th>
              <Table.Td ff="monospace">{d.pid.toString()}</Table.Td>
              <Table.Td>{formatBytes(d.diskUsage)}</Table.Td>
              <Table.Td>{formatBytes(d.size)}</Table.Td>
              <Table.Td>
                <Anchor
                  component={Link}
                  to={snapshotDumpUrl(snapshotId, d.component)}
                  size="sm"
                  aria-label={`${d.component} のダンプの goroutine を見る`}
                >
                  goroutine を見る
                </Anchor>
              </Table.Td>
            </Table.Tr>
          ))}
        </Table.Tbody>
      </Table>
    </Table.ScrollContainer>
  );
}
