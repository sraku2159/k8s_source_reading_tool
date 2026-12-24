import { Alert, Anchor, Badge, Code, Drawer, Group, NavLink, Stack, Text } from "@mantine/core";
import IconChevronRight from "@tabler/icons-react/icons/IconChevronRight";
import type { ReactNode } from "react";
import { Link } from "react-router";
import type { Loadable } from "../../api/loadable";
import { stateLabel } from "../../cluster/componentState";
import type { VersionSkew } from "../../gen/ui/v1/ui_pb";
import { componentPagePath, componentPages } from "../component/componentPageLinks";
import { LaunchArgsDetail } from "./LaunchArgsDetail";
import { launchArgsStatus } from "./launchArgsStatus";
import { ProcessFailureAlert } from "./ProcessFailureAlert";
import { stateColor } from "./stateColor";
import { summarySearch, type ComponentSummary, type Neighbor } from "./summary";
import { UnfinishedStopAlert } from "./UnfinishedStopAlert";
import { VersionSkewAlert } from "./VersionSkewAlert";

/** 処理の位置の役割ごとの書き方。全体図のノードと同じ言葉にする。 */
const positionLabels = { current: "処理が通過中", previous: "直前に通過" } as const;

/**
 * 全体図でノードを押すと右から出るパネル。ページを移らずにコンポーネントの要約を出し、そこから各ページへ進める
 * （docs/decisions/0022-ui-goal-motion-look.md の「画面ごとの分け方」）。name は開いているコンポーネントで、
 * 閉じているときは undefined。summary は全体図にないコンポーネントなら undefined。skew は、このコンポーネントが出てくる
 * バージョンの組み合わせの結果。
 */
export function ComponentSummaryPanel({
  name,
  summary,
  skew,
  onClose,
}: {
  name: string | undefined;
  summary: ComponentSummary | undefined;
  skew: Loadable<{ results: readonly VersionSkew[] }>;
  onClose: () => void;
}) {
  return (
    <Drawer
      opened={name !== undefined}
      onClose={onClose}
      position="right"
      size="md"
      title={name}
      closeButtonProps={{ "aria-label": "パネルを閉じる" }}
      transitionProps={{ duration: 200 }}
      styles={{ title: { fontFamily: "var(--mantine-font-family-monospace)", fontWeight: 600 } }}
    >
      {summary === undefined ? (
        <Text size="sm">全体図に {name} はありません。</Text>
      ) : (
        <SummaryBody summary={summary} skew={skew} />
      )}
    </Drawer>
  );
}

function SummaryBody({
  summary,
  skew,
}: {
  summary: ComponentSummary;
  skew: Loadable<{ results: readonly VersionSkew[] }>;
}) {
  const { name, state } = summary;
  return (
    <Stack gap="lg">
      <Stack gap="xs">
        <Group gap="xs">
          <Badge variant="light" color={stateColor(state?.state)} aria-label="状態">
            {state ? stateLabel(state.state) : "状態を取得中"}
          </Badge>
          {summary.position === undefined ? null : (
            <Text component="span" size="sm" fw={600} c="flow" aria-label="処理">
              {positionLabels[summary.position]}
            </Text>
          )}
        </Group>
        {summary.function === "" ? null : (
          <Text size="sm" aria-label="通っている関数">
            通っている関数: <Code style={{ overflowWrap: "anywhere" }}>{summary.function}</Code>
          </Text>
        )}
        {state?.buildError ? (
          <Alert color="danger" aria-label="ビルドの失敗">
            ビルドに失敗しました: {state.buildError}{" "}
            <Anchor component={Link} to={`${componentPagePath(name, "logs")}?kind=build`} inherit>
              ビルドのログを見る
            </Anchor>
          </Alert>
        ) : null}
        {state?.failure ? (
          <ProcessFailureAlert key={name} name={name} failure={state.failure} launchArgs={state.launchArgs} />
        ) : null}
        <UnfinishedStopAlert state={state} />
        <VersionSkewAlert skew={skew} />
      </Stack>
      <Part title="起動オプションと環境変数">
        <LaunchArgsDetail status={launchArgsStatus(state)} />
      </Part>
      <Part title="つながる先">
        <Neighbors neighbors={summary.outgoing} />
      </Part>
      <Part title="つながる元">
        <Neighbors neighbors={summary.incoming} />
      </Part>
      <Part title="先に起動するコンポーネント">
        {summary.dependsOn.length === 0 ? (
          <None />
        ) : (
          <Text size="sm" ff="monospace">
            {summary.dependsOn.join("、")}
          </Text>
        )}
      </Part>
      <Pages name={name} />
    </Stack>
  );
}

/** 要約の1つのまとまり。見出しと中身を出す。 */
function Part({ title, children }: { title: string; children: ReactNode }) {
  return (
    <Stack component="section" gap={4} aria-label={title}>
      <Text component="h3" size="sm" fw={600} m={0}>
        {title}
      </Text>
      {children}
    </Stack>
  );
}

function None() {
  return (
    <Text size="sm" c="dimmed">
      なし
    </Text>
  );
}

/** つながりの相手の一覧。相手の名前を押すと、パネルをその相手の要約に切り替える。 */
function Neighbors({ neighbors }: { neighbors: readonly Neighbor[] }) {
  if (neighbors.length === 0) {
    return <None />;
  }
  return (
    <Stack component="ul" gap={2} m={0} p={0} style={{ listStyle: "none" }}>
      {neighbors.map((n) => (
        <Group component="li" key={n.name} gap="xs">
          <Anchor component={Link} to={summarySearch(n.name)} size="sm" ff="monospace">
            {n.name}
          </Anchor>
          {n.label === "" ? null : (
            <Text component="span" size="xs" c="dimmed">
              {n.label}
            </Text>
          )}
        </Group>
      ))}
    </Stack>
  );
}

/** コンポーネントの子のページへのリンク。押すとパネルを閉じてそのページに移る。 */
function Pages({ name }: { name: string }) {
  return (
    <Stack component="nav" gap={0} aria-label={`${name} のページ`}>
      <Text component="h3" size="sm" fw={600} m={0} mb={4}>
        ページを開く
      </Text>
      {componentPages.map((p) => (
        <NavLink
          key={p.to}
          component={Link}
          to={componentPagePath(name, p.to)}
          viewTransition
          label={p.label}
          rightSection={<IconChevronRight size={14} stroke={1.6} aria-hidden />}
        />
      ))}
    </Stack>
  );
}
