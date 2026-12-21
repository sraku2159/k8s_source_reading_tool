import { Alert, List, Stack, Text } from "@mantine/core";
import type { Header } from "../../gen/trace/v1/trace_pb";
import { unplacedGroups } from "./unplacedProbes";

/**
 * 記録を始めたときに参照先のソースに置けなかったので観測しなかった定義（#786）。観測しなかったことを隠さず、どの定義か、
 * なぜか、関連付けがどうなるかを出す。置けなかった定義がなければ何も出さない。
 */
export function UnplacedProbesNote({ header }: { header: Header | undefined }) {
  const groups = unplacedGroups(header);
  if (groups.length === 0) {
    return null;
  }
  return (
    <Alert color="warning" title="観測しなかった定義">
      <Stack gap="xs">
        <Text size="sm">
          記録を始めたとき、次の定義は参照先のソースに置けなかったので観測していません。この観測を使う関連付けは弱くなります。
        </Text>
        {groups.map((g) => (
          <Stack key={g.component} gap={4}>
            <Text size="sm" fw={600}>
              {g.component}
            </Text>
            <List size="sm" spacing={4}>
              {g.items.map((item) => (
                <List.Item key={item.id}>
                  {item.id}（{item.where}）: {item.reason}
                </List.Item>
              ))}
            </List>
          </Stack>
        ))}
      </Stack>
    </Alert>
  );
}
