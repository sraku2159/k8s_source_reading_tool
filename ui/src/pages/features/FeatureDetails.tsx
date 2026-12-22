import { Anchor, Code, List, Stack, Table, Text } from "@mantine/core";
import { Link } from "react-router";
import { featureInfo, missingReasons, type FeatureStatusLike, type MissingReason } from "./features";
import { StateBadge } from "./FeatureMatrix";

/** 1つのコンポーネントの、機能ごとの使い方と足りないもの。 */
export function FeatureDetails({ component, features }: { component: string; features: readonly FeatureStatusLike[] }) {
  return (
    <Table.ScrollContainer minWidth={760}>
      <Table aria-label={`${component} の機能`} verticalSpacing="sm">
        <Table.Thead>
          <Table.Tr>
            <Table.Th w="26%">機能</Table.Th>
            <Table.Th>状態</Table.Th>
            <Table.Th w="28%">選んだ使い方</Table.Th>
            <Table.Th w="34%">足りないもの</Table.Th>
          </Table.Tr>
        </Table.Thead>
        <Table.Tbody>
          {features.map((f) => (
            <FeatureRow key={f.feature} component={component} status={f} />
          ))}
        </Table.Tbody>
      </Table>
    </Table.ScrollContainer>
  );
}

function FeatureRow({ component, status }: { component: string; status: FeatureStatusLike }) {
  const info = featureInfo(status.feature);
  return (
    <Table.Tr style={{ verticalAlign: "top" }}>
      <Table.Th scope="row">
        <Text size="sm" fw={600}>
          {info.label}
        </Text>
        <Text size="xs" c="dimmed">
          {info.about}
        </Text>
        {info.to && status.state !== "not-applicable" ? (
          <Anchor component={Link} to={info.to(component)} size="xs">
            この機能を使うページを開く
          </Anchor>
        ) : null}
      </Table.Th>
      <Table.Td>
        <StateBadge status={status} />
      </Table.Td>
      <Table.Td>
        <ChosenUse status={status} />
      </Table.Td>
      <Table.Td>
        <Missing reasons={missingReasons(status.missing)} />
      </Table.Td>
    </Table.Tr>
  );
}

/** 選んだ候補。使えないときは、いちばん近い候補。まだ分からないときは、事実がそろうと替わるので出さない。 */
function ChosenUse({ status }: { status: FeatureStatusLike }) {
  if (status.state === "undetermined") {
    return (
      <Text size="sm" c="dimmed">
        まだ決まっていません
      </Text>
    );
  }
  if (status.candidate === "") {
    return (
      <Text size="sm" c="dimmed">
        なし
      </Text>
    );
  }
  const chosen = status.state === "usable" || status.state === "usable-non-default";
  return (
    <Stack gap={4}>
      <Text size="sm">{status.description}</Text>
      {status.nonDefault.length > 0 ? (
        <Text size="sm">
          足す設定（デフォルトではありません）: <Code>{status.nonDefault.join(" ")}</Code>
        </Text>
      ) : null}
      <Text size="xs" c="dimmed">
        {chosen ? "選んだ候補" : "いちばん近い候補"}: {status.candidate}
      </Text>
    </Stack>
  );
}

/** まとめた理由で、名前をそのまま並べる数。超えたら数だけを出す。 */
const maxNeeds = 3;

function Missing({ reasons }: { reasons: readonly MissingReason[] }) {
  if (reasons.length === 0) {
    return (
      <Text size="sm" c="dimmed">
        なし
      </Text>
    );
  }
  return (
    <List size="sm" spacing={4}>
      {reasons.map((r) => (
        <List.Item key={r.needs[0]} style={{ overflowWrap: "anywhere" }}>
          {r.needs.slice(0, maxNeeds).join("、")}
          {r.needs.length > maxNeeds ? `、ほか ${String(r.needs.length - maxNeeds)} 個` : ""}
          <Text size="xs" c="dimmed">
            {r.now}
          </Text>
        </List.Item>
      ))}
    </List>
  );
}
