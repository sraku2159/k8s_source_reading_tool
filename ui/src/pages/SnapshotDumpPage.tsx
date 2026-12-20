import { Anchor, Group, Stack, Text, Title } from "@mantine/core";
import { Link, useParams } from "react-router";
import { DumpGoroutines } from "./dump/DumpGoroutines";
import { snapshotsUrl } from "./snapshot/snapshots";
import { useSnapshotDumpReader } from "./snapshot/useSnapshotDump";

/**
 * スナップショットの1つのコンポーネントのダンプの中を見るページ。取った瞬間の goroutine を並べ、選んだ goroutine の
 * スタックと、各フレームの引数とローカル変数を右のパネルに出す。まだ読んでいない値の中身は、ボタンで読む。
 * ダンプはコンテナのエージェントが開く（docs/decisions/0011-snapshot-storage.md）。開くのに時間がかかることがある。
 */
export function SnapshotDumpPage() {
  const { snapshotId = "", component = "" } = useParams();
  const reader = useSnapshotDumpReader(snapshotId, component);
  return (
    <DumpGoroutines
      key={reader.key}
      reader={reader}
      header={
        <>
          <Title order={1} size="h2">
            スナップショット {snapshotId} の {component}
          </Title>
          <Stack gap={4}>
            <Text size="sm" c="dimmed">
              スナップショットを取った瞬間の goroutine
              です。1つ選ぶと、そのスタックと引数・ローカル変数を右のパネルに出します。
            </Text>
            <Group>
              <Anchor component={Link} to={snapshotsUrl(snapshotId)} size="sm">
                スナップショットの一覧に戻る
              </Anchor>
            </Group>
          </Stack>
        </>
      }
    />
  );
}
