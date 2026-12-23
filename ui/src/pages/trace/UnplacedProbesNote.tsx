import { Alert, Anchor, List, Stack, Text } from "@mantine/core";
import { Link } from "react-router";
import type { Trace } from "../../gen/ui/v1/ui_pb";
import { componentProbesLink } from "../probes/probes";
import { UnplacedItemList } from "./UnplacedItemList";
import { unplacedGroups, type UnplacedGroup } from "./unplacedProbes";

/**
 * 参照先のソースに置けなかったか、トレーサーが外したので観測しなかった定義（#786）。観測しなかったことを隠さず、どの定義か、
 * なぜか、関連付けがどうなるか、直せるならどこで直すかを出す。記録の途中から観測した定義は、いつからかと一緒に分けて出す。
 * 観測しなかった定義がなければ何も出さない。trace.result がなければ記録の途中。
 */
export function UnplacedProbesNote({ trace }: { trace: Pick<Trace, "header" | "result" | "steps"> }) {
  const { header, result, steps } = trace;
  const { unobserved, observedLater } = unplacedGroups(header, result, steps);
  return (
    <>
      {unobserved.length > 0 ? (
        <Alert color="warning" title="観測しなかった定義">
          <Stack gap="xs">
            <Text size="sm">
              次の定義は観測できないので、外して記録しました。外しているあいだ、その処理はトレースに出ません。この観測を使う関連付けは弱くなります。
            </Text>
            {result === undefined ? (
              <Text size="sm">
                記録の途中なので、記録を始めたときの状態です。途中で直した定義は、記録が終わると、いつから観測したかを出します。
              </Text>
            ) : null}
            <Groups groups={unobserved} />
          </Stack>
        </Alert>
      ) : null}
      {observedLater.length > 0 ? (
        <Alert color="info" title="記録の途中から観測した定義">
          <Stack gap="xs">
            <Text size="sm">
              次の定義は、観測できないあいだ外していて、記録の途中で観測を始めました。外していたあいだの処理はトレースに出ません。
            </Text>
            <Groups groups={observedLater} />
          </Stack>
        </Alert>
      ) : null}
    </>
  );
}

function Groups({ groups }: { groups: UnplacedGroup[] }) {
  return groups.map((g) => (
    <Stack key={g.component} gap={4}>
      <Text size="sm" fw={600}>
        {g.component}
      </Text>
      <List size="sm" spacing={4}>
        <UnplacedItemList items={g.items} />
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
  ));
}
