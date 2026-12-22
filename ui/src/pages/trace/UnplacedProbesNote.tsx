import { Alert, Anchor, List, Stack, Text } from "@mantine/core";
import { Link } from "react-router";
import type { Header, Result } from "../../gen/trace/v1/trace_pb";
import { componentProbesLink } from "../probes/probes";
import { unplacedGroups } from "./unplacedProbes";

/**
 * 参照先のソースに置けなかったか、トレーサーが外したので観測しなかった定義（#786）。観測しなかったことを隠さず、どの定義か、
 * なぜか、関連付けがどうなるか、直せるならどこで直すかを出す。観測しなかった定義がなければ何も出さない。
 */
export function UnplacedProbesNote({ header, result }: { header: Header | undefined; result?: Result }) {
  const groups = unplacedGroups(header, result);
  if (groups.length === 0) {
    return null;
  }
  return (
    <Alert color="warning" title="観測しなかった定義">
      <Stack gap="xs">
        <Text size="sm">
          次の定義は観測できないので、外して記録しました。外しているあいだ、その処理はトレースに出ません。この観測を使う関連付けは弱くなります。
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
            {g.fixable ? (
              <Text size="sm">
                トレーサーが外した定義は、
                <Anchor component={Link} to={componentProbesLink(g.component)} size="sm">
                  {g.component} の観測する箇所
                </Anchor>
                で直せます。記録の途中ならすぐに、記録が終わっていれば次の記録から観測します。
              </Text>
            ) : null}
          </Stack>
        ))}
      </Stack>
    </Alert>
  );
}
