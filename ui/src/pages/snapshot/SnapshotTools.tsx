import { Alert, Anchor, Code, Group, Paper, Stack, Table, Text } from "@mantine/core";
import { Link } from "react-router";
import type { Snapshot } from "../../gen/ui/v1/ui_pb";
import { EmptyState } from "../../ui/EmptyState";
import { CaptureList } from "../capture/CaptureList";
import { Loading } from "../../ui/Loading";
import { LabeledValue } from "../../ui/LabeledValue";
import { formatBytes } from "../../api/bytes";
import { formatDuration } from "../../api/duration";
import { missingDumpNote, recoveredNote, snapshotAnchor, totalSize } from "./snapshots";
import { snapshotDumpUrl } from "./snapshotDump";
import { RemoveButton } from "../../ui/RemoveButton";
import { TakeSnapshot } from "./TakeSnapshot";
import { useSnapshots } from "./useSnapshots";
import { formatDateTime } from "../../api/timestamp";

/**
 * スナップショット（すべてのコンポーネントの同じ瞬間のコアダンプ）を取り、一覧し、消す部品。スナップショットのページと、
 * 読む画面の横のパネルの「スナップショット」タブで使う。
 * ダンプはコンポーネントのコンテナに置かれ、ここには目録だけを出す（docs/decisions/0011-snapshot-storage.md）。
 * ダンプにはプロセスのメモリの中身（鍵やトークンを含む）が入るので、要らなくなったら消せるようにする。
 * goalId があれば（ゴールのページの横のパネル）、取ったスナップショットをそのゴールに足し、そのゴールのものだけを出す
 * （docs/decisions/0031-goal-store.md の「スナップショットをゴールに結ぶ」）。関数の入口で取ったスナップショットも、
 * そのゴールのトレースに付いたものだけを出す（0031 の「関数の入口のスナップショットをゴールに出す」）。なければクラスタ全体のものを出す。
 */
export function SnapshotTools({ goalId = "" }: { goalId?: string }) {
  const { list, reload, remove, removeError } = useSnapshots(goalId);
  return (
    <Stack gap="md">
      <Paper withBorder p="sm" radius="sm">
        <Stack gap="xs">
          <Text size="sm" c="dimmed">
            すべてのコンポーネントを短く止めて、同じ瞬間のスナップショットを取ります。記録の途中に取ると、そのトレースにスナップショットのマークが付きます。
            {goalId ? "取ったスナップショットはこのゴールに入り、ここにはこのゴールで取ったものだけを出します。" : null}
          </Text>
          <TakeSnapshot onDone={reload} goalId={goalId} />
        </Stack>
      </Paper>
      {removeError ? (
        <Alert color="danger" aria-label="削除の失敗">
          {removeError}
        </Alert>
      ) : null}
      <SnapshotListView list={list} onRemove={remove} forGoal={goalId !== ""} />
      <CaptureList goalId={goalId} />
    </Stack>
  );
}

function SnapshotListView({
  list,
  onRemove,
  forGoal,
}: {
  list: ReturnType<typeof useSnapshots>["list"];
  onRemove: (id: string) => void;
  forGoal: boolean;
}) {
  switch (list.state) {
    case "loading":
      return <Loading>スナップショットの一覧を取得中</Loading>;
    case "failed":
      return <Alert color="danger">{list.message}</Alert>;
    case "loaded":
      if (list.snapshots.length === 0 && forGoal) {
        return <EmptyState>このゴールで取ったスナップショットはまだありません。</EmptyState>;
      }
      if (list.snapshots.length === 0) {
        return (
          <EmptyState>
            スナップショットはまだありません。コンポーネントごとのコンテナを使わずに起動しているときは、スナップショットを取れないので、一覧は空のままです。
          </EmptyState>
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
        {snapshot.recovered ? (
          <Text size="sm" c="dimmed" aria-label="目録が残っていないスナップショット">
            {recoveredNote(snapshot)}
          </Text>
        ) : null}
        <Group gap="lg">
          <LabeledValue label="止めた時間">{formatDuration(snapshot.paused)}</LabeledValue>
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
              {/* PID 0 は、目録が残っていないので分からないこと。 */}
              <Table.Td ff="monospace">{d.pid > 0n ? d.pid.toString() : "不明"}</Table.Td>
              <Table.Td>{formatBytes(d.diskUsage)}</Table.Td>
              <Table.Td>{formatBytes(d.size)}</Table.Td>
              <Table.Td>
                {d.missing ? (
                  <Text size="sm" c="dimmed">
                    {missingDumpNote}
                  </Text>
                ) : (
                  <Anchor
                    component={Link}
                    to={snapshotDumpUrl(snapshotId, d.component)}
                    size="sm"
                    aria-label={`${d.component} のダンプの goroutine を見る`}
                  >
                    goroutine を見る
                  </Anchor>
                )}
              </Table.Td>
            </Table.Tr>
          ))}
        </Table.Tbody>
      </Table>
    </Table.ScrollContainer>
  );
}
