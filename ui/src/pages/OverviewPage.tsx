import { Group, Loader, Paper, Stack, Text, Title } from "@mantine/core";
import { useMemo } from "react";
import { useSearchParams } from "react-router";
import { useComponentStates } from "../cluster/useComponentStates";
import { UnreadableStates } from "../cluster/UnreadableStates";
import { ClusterControls } from "./overview/ClusterControls";
import { ComponentDiagram } from "./overview/ComponentDiagram";
import { ComponentSummaryPanel } from "./overview/ComponentSummaryPanel";
import { NotRestoredAlert } from "./overview/NotRestoredAlert";
import { UnfinishedStopsNotice } from "./overview/UnfinishedStopsNotice";
import type { PositionState } from "./overview/currentPosition";
import type { PaceSummary } from "./overview/pacing";
import { startedPins, type ComponentPins } from "./overview/componentPins";
import { useClusterSources } from "./overview/useClusterSources";
import { useCurrentPosition } from "./overview/useCurrentPosition";
import { useComponentList, type ComponentList } from "./overview/useComponentList";
import { summarize, summaryParam } from "./overview/summary";
import { useVersionSkew } from "./overview/useVersionSkew";
import { outsideReasons, skewsOf } from "./overview/versionSkew";
import type { Loadable } from "../api/loadable";
import type { ComponentSource, ComponentState, VersionSkew } from "../gen/ui/v1/ui_pb";
import { FailureAlert } from "../ui/FailureAlert";

const noSources: readonly ComponentSource[] = [];

/**
 * 全体図。クラスタの操作と手順の進み具合、コンポーネントとそのつながりの図を出す。図の各コンポーネントには
 * 今の状態を出し、押すとページを移らずに右のパネルに要約を出す。パネルから各ページへ進める。処理が今通っている
 * コンポーネントとつながりは強調する。
 */
export function OverviewPage() {
  const list = useComponentList();
  const { states, error } = useComponentStates();
  const { position, pace } = useCurrentPosition();
  const clusterSources = useClusterSources();
  const sources = clusterSources.state === "loaded" ? clusterSources.sources : noSources;
  const pins = useMemo(() => startedPins(sources), [sources]);
  const skew = useVersionSkew();
  const outside = useMemo(() => (skew.state === "loaded" ? outsideReasons(skew.results) : undefined), [skew]);
  return (
    <Stack component="section" gap="md">
      {/* ページの見出しは h1 のまま、見た目の大きさだけを h2 にそろえる。 */}
      <Title order={1} size="h2">
        全体図
      </Title>
      {clusterSources.state === "loaded" ? <NotRestoredAlert problems={clusterSources.notRestored} /> : null}
      <ClusterControls list={list} clusterSources={clusterSources} states={states} />
      <UnfinishedStopsNotice states={states} />
      <UnreadableStates states={states} />
      <FailureAlert failure={error} />
      <Diagram list={list} states={states} position={position} pace={pace} pins={pins} outside={outside} />
      <SummaryPanel list={list} states={states} position={position} skew={skew} />
    </Stack>
  );
}

/**
 * URL のクエリ（summaryParam）で選んだコンポーネントの要約のパネル。コンポーネントの一覧を読めるまでは開かない。
 * 閉じるとクエリを消す。
 */
function SummaryPanel({
  list,
  states,
  position,
  skew,
}: {
  list: ComponentList;
  states: ComponentState[];
  position: PositionState;
  skew: Loadable<{ results: readonly VersionSkew[] }>;
}) {
  const [params, setParams] = useSearchParams();
  const selected = params.get(summaryParam) ?? undefined;
  const name = list.state === "loaded" ? selected : undefined;
  const summary =
    name === undefined || list.state !== "loaded" ? undefined : summarize(name, list.components, states, position);
  const close = () =>
    setParams((p) => {
      const next = new URLSearchParams(p);
      next.delete(summaryParam);
      return next;
    });
  const own = skew.state === "loaded" && name !== undefined ? { ...skew, results: skewsOf(skew.results, name) } : skew;
  return <ComponentSummaryPanel name={name} summary={summary} skew={own} onClose={close} />;
}

function Diagram({
  list,
  states,
  position,
  pace,
  pins,
  outside,
}: {
  list: ComponentList;
  states: ComponentState[];
  position: PositionState;
  pace: PaceSummary;
  pins: ComponentPins;
  outside: Readonly<Record<string, string>> | undefined;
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
      return <FailureAlert failure={list.failure} />;
    case "loaded":
      return list.components.length > 0 ? (
        <ComponentDiagram
          components={list.components}
          states={states}
          position={position}
          pace={pace}
          pins={pins}
          outside={outside}
        />
      ) : (
        <Paper withBorder p="sm" radius="sm">
          <Text size="sm">コンポーネントがありません。</Text>
        </Paper>
      );
  }
}
