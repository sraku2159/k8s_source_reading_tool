import { Alert, Code, List, Paper, Stack, Table, Text } from "@mantine/core";
import type { CaptureSpaceComponent, CaptureSpaceFunction, Unreadable } from "../../gen/ui/v1/ui_pb";
import { ComponentCell } from "../../ui/ComponentCell";
import { formatBytes } from "../../api/bytes";
import { shortFunction } from "../../api/functionName";
import { formatDateTime } from "../../api/timestamp";
import {
  captureSpaceCaveats,
  captureSpaceFormula,
  captureSpaceTerms,
  captureSpaceUsedNote,
  componentExpected,
  describeFunctionEstimate,
  shortComponents,
} from "./captureSpace";
import { recordUnreadable } from "./captures";
import type { CaptureSpace } from "./useCaptureSpace";
import { FailureAlert } from "../../ui/FailureAlert";
import { UnreadableNotice } from "../../ui/UnreadableNotice";

/**
 * 記録を始める画面に出す、関数の入口のスナップショットの空きの見積もり（docs/decisions/0033-capture-space.md）。
 * 詳しく記録する関数がなければ何も出さない。空きが足りないコンポーネントがあれば警告にし、そのまま送ると消える
 * スナップショットの一覧を出す。どちらのときも、見積もりの式と、入った値を関数ごとに出す。
 */
export function CaptureSpaceNotice({ space }: { space: CaptureSpace }) {
  switch (space.state) {
    case "loading":
      return null;
    case "failed":
      return <FailureAlert failure={space.failure} label="スナップショットの空きの見積もりの失敗" />;
    case "loaded":
      if (space.functions.length === 0) {
        return null;
      }
      return <Estimate components={space.components} functions={space.functions} unreadable={space.unreadable} />;
  }
}

function Estimate({
  components,
  functions,
  unreadable,
}: {
  components: CaptureSpaceComponent[];
  functions: CaptureSpaceFunction[];
  unreadable: Unreadable[];
}) {
  const short = shortComponents(components);
  const held = unreadable.length > 0;
  const body = (
    <Stack gap="sm">
      {short.length > 0 && held ? (
        <>
          <Text size="sm">
            詳しく記録する関数のスナップショットを置く場所の空きが足りませんが、読めないゴールかトレースがあり、どのスナップショットを残すかを確かめられないので、このまま送っても何も消しません。空きがなくなると、記録の途中からスナップショットを取りません。
          </Text>
          <UnreadableNotice items={unreadable} />
        </>
      ) : short.length > 0 ? (
        <Text size="sm">
          詳しく記録する関数のスナップショットを置く場所の空きが足りません。このまま送ると、記録を始める前に、ゴールに結んでいない古いスナップショットから順に、空きが上限
          U に届くまで消します。消すのは下の一覧のものです。
        </Text>
      ) : (
        <Text size="sm">詳しく記録する関数のスナップショットを置く場所の空きは足りています。</Text>
      )}
      {held ? null : short.map((c) => <EvictList key={c.component} component={c} />)}
      <ComponentTable components={components} functions={functions} />
      <Text size="sm" c="dimmed">
        {captureSpaceUsedNote}
      </Text>
      <Formula functions={functions} />
    </Stack>
  );
  if (short.length > 0) {
    return (
      <Alert color="warning" title="スナップショットの空きが足りません">
        {body}
      </Alert>
    );
  }
  return (
    <Paper component="section" aria-label="スナップショットの空き" withBorder p="sm" radius="sm">
      {body}
    </Paper>
  );
}

/** コンポーネント c で、そのまま送ると消えるスナップショットと、消しても足りない分。 */
function EvictList({ component: c }: { component: CaptureSpaceComponent }) {
  return (
    <Stack gap={4}>
      <Text size="sm" fw={600}>
        {c.component} で消すスナップショット（{c.evict.length} 個）
      </Text>
      {c.evict.length > 0 ? (
        <List size="sm" aria-label={`${c.component} で消すスナップショット`}>
          {c.evict.map((x) => (
            <List.Item key={x.id}>
              <Code>{x.id}</Code>（<time>{formatDateTime(x.at)}</time>、
              {recordUnreadable(x) ? "目録を読めないので、取った関数は分かりません" : shortFunction(x.function)}、
              {formatBytes(x.diskUsage)}）
            </List.Item>
          ))}
        </List>
      ) : null}
      {c.shortfall > 0n ? (
        <Text size="sm">
          消せるものを全部消しても {formatBytes(c.shortfall)}{" "}
          足りません。ゴールに結んだスナップショットと、記録中のスナップショットは消しません。空きがなくなると、記録の途中からスナップショットを取りません。
        </Text>
      ) : null}
    </Stack>
  );
}

/** コンポーネントごとの空きと、上限 U、期待値 E。大きさの値は「2.0 GiB」が2行に折れないように、折り返さない。 */
function ComponentTable({
  components,
  functions,
}: {
  components: CaptureSpaceComponent[];
  functions: CaptureSpaceFunction[];
}) {
  return (
    <Table.ScrollContainer minWidth={640}>
      <Table aria-label="コンポーネントごとのスナップショットの空き" fz="sm" withTableBorder>
        <Table.Thead>
          <Table.Tr>
            <Table.Th>コンポーネント</Table.Th>
            <Table.Th>使っている量 / 上限</Table.Th>
            <Table.Th>空き</Table.Th>
            <Table.Th>多くてもこれ以下（U）</Table.Th>
            <Table.Th>たぶんこのくらい（E）</Table.Th>
          </Table.Tr>
        </Table.Thead>
        <Table.Tbody>
          {components.map((c) => (
            <Table.Tr key={c.component}>
              <ComponentCell name={c.component} />
              <Table.Td>
                <Bytes value={c.used} /> / <Bytes value={c.budget} />
              </Table.Td>
              <Table.Td>
                <Bytes value={c.free > 0n ? c.free : 0n} />
              </Table.Td>
              <Table.Td>
                <Bytes value={c.upper} />
                {c.unknownSize ? "（見積もれない関数を除く）" : ""}
              </Table.Td>
              <Table.Td>
                <Expected component={c} functions={functions} />
              </Table.Td>
            </Table.Tr>
          ))}
        </Table.Tbody>
      </Table>
    </Table.ScrollContainer>
  );
}

/** コンポーネントの期待値 E。E に入れなかった関数があれば、その数を書き添える。 */
function Expected({ component, functions }: { component: CaptureSpaceComponent; functions: CaptureSpaceFunction[] }) {
  const e = componentExpected(component, functions);
  if (!e) {
    return <>出せません</>;
  }
  return (
    <>
      <Bytes value={e.expected} />
      {e.excluded > 0 ? `（E を出せない関数 ${e.excluded} 個を除く）` : ""}
    </>
  );
}

/** 折り返さない大きさ（数と単位のあいだで行が分かれないように）。 */
function Bytes({ value }: { value: bigint }) {
  return <span style={{ whiteSpace: "nowrap" }}>{formatBytes(value)}</span>;
}

/** 見積もりの式、値の意味、関数ごとに入った値、外れやすい場面。 */
function Formula({ functions }: { functions: CaptureSpaceFunction[] }) {
  return (
    <Stack gap={4} aria-label="見積もりの式">
      <Text size="sm" fw={600}>
        見積もりの式
      </Text>
      {captureSpaceFormula.map((f) => (
        <Code key={f} block>
          {f}
        </Code>
      ))}
      <List size="sm" aria-label="式の値の意味">
        {captureSpaceTerms.map((t) => (
          <List.Item key={t.term}>
            <Code>{t.term}</Code>: {t.meaning}
          </List.Item>
        ))}
      </List>
      <Text size="sm">
        空きが U より少ないと警告し、そのまま送ると、空きが U
        に届くまで消します。新しい記録でスナップショットを取れなくなるほうが、古いものが消えるより困るためです。
      </Text>
      <List size="sm" aria-label="関数ごとの見積もり">
        {functions.map((f) => (
          <List.Item key={`${f.component}/${f.function}`}>
            {f.component} の <Code title={f.function}>{shortFunction(f.function)}</Code>: {describeFunctionEstimate(f)}
          </List.Item>
        ))}
      </List>
      <Text size="sm" fw={600}>
        外れやすい場面
      </Text>
      <List size="sm" aria-label="見積もりが外れやすい場面">
        {captureSpaceCaveats.map((c) => (
          <List.Item key={c}>{c}</List.Item>
        ))}
      </List>
    </Stack>
  );
}
