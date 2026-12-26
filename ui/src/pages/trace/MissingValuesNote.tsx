import { Alert, List, Stack, Text } from "@mantine/core";
import type { Header } from "../../gen/trace/v1/trace_pb";
import { missingValueGroups } from "./unplacedProbes";

/**
 * 観測はしたが、読む項目がビルドしたバイナリにないので取り出さなかった値と、その理由。取り出さなかった値がなければ
 * 何も出さない。
 */
export function MissingValuesNote({ header }: { header: Header | undefined }) {
  const groups = missingValueGroups(header);
  if (groups.length === 0) {
    return null;
  }
  return (
    <Alert color="info" title="取り出さなかった値">
      <Stack gap="xs">
        <Text size="sm">
          次の値は、ビルドしたバイナリに読むフィールドがないので取り出していません。同じ観測のほかの値は記録しています。この値を使う関連付けはできません。
        </Text>
        {groups.map((g) => (
          <Stack key={g.component} gap={4}>
            <Text size="sm" fw={600}>
              {g.component}
            </Text>
            <List size="sm" spacing={4}>
              {g.items.map((item) => (
                <List.Item key={item.reason}>
                  {item.reason}（{item.values.join("、")}）
                </List.Item>
              ))}
            </List>
          </Stack>
        ))}
      </Stack>
    </Alert>
  );
}
