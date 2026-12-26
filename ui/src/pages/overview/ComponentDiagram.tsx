import { Badge, Code, Group, Paper, Text, useComputedColorScheme } from "@mantine/core";
import { Handle, Position, ReactFlow, type EdgeTypes, type NodeProps, type NodeTypes } from "@xyflow/react";
import "@xyflow/react/dist/style.css";
import { useMemo, type CSSProperties } from "react";
import { Link } from "react-router";
import { stateLabel } from "../../cluster/componentState";
import type { Component, ComponentState } from "../../gen/ui/v1/ui_pb";
import type { ComponentPins } from "./componentPins";
import type { PositionState } from "./currentPosition";
import {
  highlightEdges,
  highlightNodes,
  passingEdgeType,
  toEdges,
  toNodes,
  type ComponentNode,
  type NodePosition,
} from "./flow";
import type { LaunchChanges } from "./launchMode";
import { paceNote, type PaceSummary } from "./pacing";
import { PassingEdge } from "./PassingEdge";
import { stateColor } from "./stateColor";
import { summarySearch } from "./summary";

/**
 * 処理の位置にあるノードの背景と、その役割の表示名。色は Mantine の CSS 変数で指定し、色の切り替え（ダークモード）に
 * 合わせて変わるようにする。
 */
const positionBackgrounds: Record<NodePosition, string> = {
  current: "var(--mantine-color-flow-light)",
  previous: "var(--mantine-color-flowTrail-light)",
};
const positionLabels: Record<NodePosition, string> = { current: "処理が通過中", previous: "直前に通過" };

/**
 * ノードの class。kd-node で色が替わるときに滑らかに移り、今通っているノードは kd-glow でゆっくり光らせる
 * （ui/motion.css）。
 */
function nodeClassName(position: NodePosition | undefined): string {
  return position === "current" ? "nopan kd-node kd-glow" : "nopan kd-node";
}

/**
 * コンポーネントのノード。名前と今の状態を出し、押すと右のパネルにそのコンポーネントの要約を出す（OverviewPage）。処理が今通っているか直前に通ったノードは、背景の
 * 色を替え、そのことを書く。つながりの線は、依存する側の左から出て、つながる先の右に入る（依存先ほど左の列に置くため）。
 */
function ComponentBox({ data }: NodeProps<ComponentNode>) {
  const label = data.state === undefined ? "状態を取得中" : stateLabel(data.state);
  // ノードの幅に収まるように、短く書く。全文は title と、押して出るパネルにある。
  const running = data.keepsRunning ? "・動作中" : "";
  const color = stateColor(data.state);
  // ノードを選ばせも動かさせもしないので、React Flow はノードの外側に pointer-events: none を付け、押すと下の pane が
  // 受け取る。リンクを押せるよう、ノードの中だけ pointer-events を戻す。nopan で、ノードの上を押したときに図が動かない
  // ようにする。
  return (
    <div
      className={nodeClassName(data.position)}
      data-state={data.state}
      data-position={data.position}
      style={{
        boxSizing: "border-box",
        pointerEvents: "all",
        width: "100%",
        height: "100%",
        border: `2px solid var(--mantine-color-${color}-filled)`,
        borderRadius: "var(--mantine-radius-sm)",
        background: data.position === undefined ? "var(--mantine-color-body)" : positionBackgrounds[data.position],
      }}
    >
      <Handle type="target" position={Position.Right} isConnectable={false} />
      <Link
        to={summarySearch(data.name)}
        style={{
          display: "flex",
          flexDirection: "column",
          justifyContent: "center",
          gap: 4,
          height: "100%",
          padding: "4px 8px",
          boxSizing: "border-box",
          color: "var(--mantine-color-text)",
          textDecoration: "none",
        }}
      >
        <Text component="strong" size="sm" fw={700} lh={1.2} style={{ overflowWrap: "anywhere" }}>
          {data.name}
        </Text>
        <span style={{ display: "flex", alignItems: "center", gap: 6 }}>
          <Badge
            component="span"
            size="sm"
            variant="light"
            color={color}
            aria-label={`${data.name} の状態`}
            title={data.keepsRunning ? "最後のビルドに失敗しました。前のビルドのプロセスが動いています。" : undefined}
          >
            {label}
            {running}
          </Badge>
          <VersionBadge name={data.name} pinned={data.pinned} outside={data.outside} />
          <LaunchBadge name={data.name} changes={data.changes} />
          {data.position === undefined ? null : (
            <Text component="span" size="xs" fw={600} c="flow" aria-label={`${data.name} の処理`}>
              {positionLabels[data.position]}
            </Text>
          )}
        </span>
      </Link>
      <Handle type="source" position={Position.Left} isConnectable={false} />
    </div>
  );
}

/**
 * このコンポーネントだけのバージョン pinned と、バージョンの組み合わせが公式の範囲から外れること（outside はその理由）。
 * ノードの幅に収まるよう、1つにまとめる。理由の全文は、ノードを押して出るパネルにもある。
 */
function VersionBadge({ name, pinned, outside }: { name: string; pinned?: string; outside?: string }) {
  if (pinned === undefined && outside === undefined) {
    return null;
  }
  const built = pinned === undefined ? [] : [`このコンポーネントだけ ${pinned} でビルドしました。`];
  return (
    <Badge
      component="span"
      size="sm"
      variant="outline"
      color={outside === undefined ? "neutral" : "warning"}
      tt="none"
      miw={0}
      title={[...built, ...(outside === undefined ? [] : [outside])].join("")}
      aria-label={pinned === undefined ? `${name} のバージョンの組み合わせ` : `${name} だけのバージョン`}
    >
      {[...(pinned === undefined ? [] : [pinned]), ...(outside === undefined ? [] : ["範囲外"])].join(" ")}
    </Badge>
  );
}

/**
 * 最後の起動で、このツールがしたこと。起動オプションを変えたら、本来の動きと違うことがあるので警告の色で出す。環境変数を渡した
 * だけなら、動かすマシンの都合で要るものなので灰色で出す（docs/decisions/0036-dynamic-capabilities.md の「ストリーム」）。両方なら
 * 起動オプションのほうを出し、環境変数の数は title に添える。
 */
function LaunchBadge({ name, changes: { options, env } }: { name: string; changes: LaunchChanges }) {
  if (options === 0 && env === 0) {
    return null;
  }
  const changed = options > 0;
  const done = [
    ...(changed ? [`起動オプションを ${options} 個変えました。`] : []),
    ...(env > 0 ? [`環境変数を ${env} 個渡しました。`] : []),
  ].join("");
  return (
    <Badge
      component="span"
      size="sm"
      variant="outline"
      color={changed ? "warning" : "neutral"}
      miw={0}
      title={`このツールが、起動のときに${done}押すと内容を読めます。`}
      aria-label={`${name} の起動設定`}
    >
      {changed ? "起動設定に変更あり" : "環境変数を渡した"}
    </Badge>
  );
}

/** 遅れていないこと。 */
const noDelay: PaceSummary = { waiting: 0, skipped: 0 };

const nodeTypes: NodeTypes = { component: ComponentBox };
const edgeTypes: EdgeTypes = { [passingEdgeType]: PassingEdge };

/**
 * コンポーネントとそのつながりの図。配置は依存の順から決め、利用者には動かさせない。処理が今通っているコンポーネントと、
 * 直前のコンポーネントとのつながりを強調し、通っている関数を図の上に書く。pace は、強調が処理にどれだけ遅れているか
 * （useCurrentPosition。強調は通った順に少しずつ進めるので、実際の処理より遅れることがある）。
 * pins のコンポーネントには、そのコンポーネントだけのバージョンを添える。outside は、バージョンの組み合わせが公式の範囲から外れる
 * コンポーネントと、その理由。
 */
export function ComponentDiagram({
  components,
  states,
  position,
  pace = noDelay,
  pins,
  outside,
}: {
  components: readonly Component[];
  states: readonly ComponentState[];
  position: PositionState;
  pace?: PaceSummary;
  pins?: ComponentPins;
  outside?: Readonly<Record<string, string>>;
}) {
  const placed = useMemo(() => toNodes(components, states, pins, outside), [components, states, pins, outside]);
  const nodes = useMemo(() => highlightNodes(placed, position), [placed, position]);
  const lines = useMemo(() => toEdges(components), [components]);
  const edges = useMemo(() => highlightEdges(lines, position), [lines, position]);
  // 図の線の色を、画面の色（明るい・暗い）に合わせる。React Flow は class の light と dark で色を決める。
  const colorScheme = useComputedColorScheme("light");
  return (
    <Paper withBorder radius="sm">
      <PositionCaption position={position} pace={pace} />
      <div
        aria-label="コンポーネントの図"
        style={{ height: 420, borderTop: "1px solid var(--mantine-color-default-border)" }}
      >
        <ReactFlow
          nodes={nodes}
          edges={edges}
          nodeTypes={nodeTypes}
          edgeTypes={edgeTypes}
          nodesDraggable={false}
          nodesConnectable={false}
          nodesFocusable={false}
          edgesFocusable={false}
          elementsSelectable={false}
          fitView
          // スマートフォンの幅でも、図の端が切れずに全部入るまで縮める（デフォルトの 0.5 では収まらない）。拡げるのは、つまむか Ctrl と車輪。
          minZoom={0.2}
          className={colorScheme}
          style={flowColors}
        />
      </div>
    </Paper>
  );
}

/**
 * 図の色を Mantine の色に合わせる。背景は透かして、まわりの枠（Paper）と同じ色にする（React Flow の暗い色の背景は
 * Mantine の暗い色と少し違う）。通っていない線は、暗い色でも見えるよう、明るい色と暗い色のどちらでも読める灰色にする。
 * 右下の React Flow の表示の背景も、画面の背景の色にする。
 */
const flowColors = {
  "--xy-background-color": "transparent",
  "--xy-edge-stroke": "var(--mantine-color-neutral-5)",
  "--xy-attribution-background-color": "var(--mantine-color-body)",
} as CSSProperties;

/**
 * 処理が今通っているコンポーネントと関数。強調が出たり消えたりしても図がずれないよう、通っていなくても行を残す。
 * 強調が遅れていれば、そのことと残りの数、飛ばした数を書く（paceNote）。
 */
function PositionCaption({ position: { current }, pace }: { position: PositionState; pace: PaceSummary }) {
  const note = paceNote(pace);
  return (
    <Group gap="sm" px="sm" py={6} wrap="wrap">
      <Text component="div" size="sm" aria-label="処理の現在地">
        {current === undefined ? "処理の現在地: なし" : `処理の現在地: ${current.component}`}
        {current === undefined || current.function === "" ? null : (
          <Code ml="xs" style={{ overflowWrap: "anywhere" }}>
            {current.function}
          </Code>
        )}
      </Text>
      {note === undefined ? null : (
        <Text component="div" size="xs" c="dimmed" aria-label="強調の遅れ">
          {note}
        </Text>
      )}
    </Group>
  );
}
