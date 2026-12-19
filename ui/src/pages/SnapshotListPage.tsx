import { Stack, Title } from "@mantine/core";
import { SnapshotTools } from "./snapshot/SnapshotTools";

/** スナップショットのページ。中身は読む画面の横のパネルの「スナップショット」タブと同じ部品（SnapshotTools）。 */
export function SnapshotListPage() {
  return (
    <Stack component="section" gap="md">
      <Title order={1} size="h2">
        スナップショット
      </Title>
      <SnapshotTools />
    </Stack>
  );
}
