import { Alert, Anchor, List, Stack, Text } from "@mantine/core";
import { Link } from "react-router";
import type { ComponentState } from "../../gen/ui/v1/ui_pb";
import { summarySearch } from "./summary";
import { ErrorDetail } from "../../ui/ErrorDetail";
import { describeUnfinishedStop, unfinishedStops } from "./unfinishedStops";

/**
 * 止め終えられないコンポーネントと、ほかのコンポーネントがどうなったかと、次にすること。クラスタの停止と起動は、止め終えられないものが
 * あると失敗するので、クラスタの操作のすぐ下に出す。すべて止め終えられていれば何も出さない。
 */
export function UnfinishedStopsNotice({ states }: { states: readonly ComponentState[] }) {
  const { stuck, running } = unfinishedStops(states);
  if (stuck.length === 0) {
    return null;
  }
  return (
    <Alert color="warning" title="止め終えられないコンポーネントがあります">
      <Stack gap="xs">
        <Text size="sm">次のコンポーネントは、強制終了しましたが、プロセスがまだ残っています。</Text>
        <List size="sm" spacing={4}>
          {stuck.map(({ name, reason }) => (
            <List.Item key={name} style={{ overflowWrap: "anywhere" }}>
              <Anchor component={Link} to={summarySearch(name)} inherit ff="monospace">
                {name}
              </Anchor>
              : {describeUnfinishedStop(reason)}
              <ErrorDetail text={reason} />
            </List.Item>
          ))}
        </List>
        <Text size="sm">
          {running.length === 0
            ? "ほかのコンポーネントは止まっています。"
            : `ほかに、${running.join("、")} が動いています。`}
        </Text>
        <Text size="sm">
          取り付いているのは、このツールが動かしたものではないので、このツールからは終わらせません。デバッガが終わると、コンポーネントはひとりでに止まります。そのあとで、クラスタを停止し直すか、起動し直せます。
        </Text>
      </Stack>
    </Alert>
  );
}
