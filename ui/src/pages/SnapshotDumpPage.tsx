import { Anchor, Group, Stack, Text, Title } from "@mantine/core";
import { Link, useParams } from "react-router";
import { DumpGoroutines } from "./dump/DumpGoroutines";
import { snapshotsUrl } from "./snapshot/snapshots";
import { useSnapshotDumpReader } from "./snapshot/useSnapshotDump";

/**
 * スナップショットの1つのコンポーネントのダンプの中を見るページ。取った瞬間の goroutine を並べ、開いた goroutine の
 * スタックと、各フレームの引数とローカル変数を出す。まだ読んでいない値の中身は、ボタンで読む。
 * ダンプはコンテナのエージェントが開く（docs/decisions/0011-snapshot-storage.md）。開くのに時間がかかることがある。
 */
export function SnapshotDumpPage() {
  const { snapshotId = "", component = "" } = useParams();
  const reader = useSnapshotDumpReader(snapshotId, component);
  return (
    <Stack component="section" gap="md">
      <Title order={1} size="h2">
        スナップショット {snapshotId} の {component}
      </Title>
      <Stack gap={4}>
        <Text size="sm" c="dimmed">
          スナップショットを取った瞬間の goroutine です。開くと、そのスタックと引数・ローカル変数を出します。
        </Text>
        <Group>
          <Anchor component={Link} to={snapshotsUrl(snapshotId)} size="sm">
            スナップショットの一覧に戻る
          </Anchor>
        </Group>
      </Stack>
      <DumpGoroutines key={reader.key} reader={reader} />
    </Stack>
  );
}
