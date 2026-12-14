import { Alert, Group, Loader, Paper, Stack, Text, Title } from "@mantine/core";
import { useComponentStates } from "../cluster/useComponentStates";
import { ClusterControls } from "./overview/ClusterControls";
import { ComponentDiagram } from "./overview/ComponentDiagram";
import type { PositionState } from "./overview/currentPosition";
import { useCurrentPosition } from "./overview/useCurrentPosition";
import { useComponentList, type ComponentList } from "./overview/useComponentList";
import type { ComponentState } from "../gen/ui/v1/ui_pb";

/**
 * 全体図。クラスタの操作と手順の進み具合、コンポーネントとそのつながりの図を出す。図の各コンポーネントには
 * 今の状態を出し、押すと詳細ページに移る。処理が今通っているコンポーネントとつながりは強調する。
 */
export function OverviewPage() {
  const list = useComponentList();
  const { states, error } = useComponentStates();
  const position = useCurrentPosition();
  return (
    <Stack component="section" gap="md">
      {/* ページの見出しは h1 のまま、見た目の大きさだけを h2 にそろえる。 */}
      <Title order={1} size="h2">
        全体図
      </Title>
      <ClusterControls />
      {error ? <Alert color="danger">状態を読めませんでした: {error}</Alert> : null}
      <Diagram list={list} states={states} position={position} />
    </Stack>
  );
}

function Diagram({
  list,
  states,
  position,
}: {
  list: ComponentList;
  states: ComponentState[];
  position: PositionState;
}) {
  switch (list.state) {
    case "loading":
      return (
        <Group gap="xs">
          <Loader size="sm" />
          <Text size="sm">コンポーネントを取得中</Text>
        </Group>
      );
    case "failed":
      return <Alert color="danger">コンポーネントを読めませんでした: {list.message}</Alert>;
    case "loaded":
      return list.components.length > 0 ? (
        <ComponentDiagram components={list.components} states={states} position={position} />
      ) : (
        <Paper withBorder p="sm" radius="sm">
          <Text size="sm">コンポーネントがありません。</Text>
        </Paper>
      );
  }
}
