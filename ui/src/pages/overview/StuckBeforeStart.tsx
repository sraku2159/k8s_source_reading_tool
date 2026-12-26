import { Alert, List, Stack, Text } from "@mantine/core";
import type { ComponentState } from "../../gen/ui/v1/ui_pb";
import { describeUnfinishedStop, unfinishedStops } from "./unfinishedStops";

/**
 * 起動の前の確認に出す、停止が完了しないコンポーネント。起動は、ビルドのあとで前のプロセスをすべて止めるので、残っていると
 * そこで失敗し、ほかのコンポーネントは止まったままになる（usecase.Cluster.Start）。そのあいだにデバッガが終わることもあるので、起動は
 * 止めない。なければ何も出さない。
 */
export function StuckBeforeStart({ states }: { states: readonly ComponentState[] }) {
  const { stuck } = unfinishedStops(states);
  if (stuck.length === 0) {
    return null;
  }
  return (
    <Alert color="warning" title="停止が完了しないコンポーネントがあります">
      <Stack gap="xs">
        <Text size="sm">
          起動すると、ビルドしたあとに前のプロセスをすべて止めます。次のコンポーネントが残っていると、そこで起動に失敗し、ほかのコンポーネントも止まったままになります。
        </Text>
        <List size="sm" spacing={4}>
          {stuck.map(({ name, reason }) => (
            <List.Item key={name} style={{ overflowWrap: "anywhere" }}>
              {name}: {describeUnfinishedStop(reason)}
            </List.Item>
          ))}
        </List>
      </Stack>
    </Alert>
  );
}
