import { Handle, Position, ReactFlow, type NodeProps, type NodeTypes } from "@xyflow/react";
import "@xyflow/react/dist/style.css";
import { useMemo } from "react";
import { Link } from "react-router";
import { stateLabel } from "../../cluster/componentState";
import type { Component, ComponentState } from "../../gen/ui/v1/ui_pb";
import type { PositionState } from "./currentPosition";
import { highlightEdges, highlightNodes, toEdges, toNodes, type ComponentNode, type NodePosition } from "./flow";

/** 状態ごとの箱の枠の色。知らない状態は既定の色にする。 */
const stateColors: Record<string, string> = {
  building: "#b7791f",
  initializing: "#2b6cb0",
  running: "#2f855a",
  "shutting-down": "#6b46c1",
  failed: "#c53030",
};

/** 処理の位置にある箱の背景と、その役割の表示名。 */
const positionBackgrounds: Record<NodePosition, string> = { current: "#feebc8", previous: "#fffaf0" };
const positionLabels: Record<NodePosition, string> = { current: "処理が通過中", previous: "直前に通過" };

/**
 * コンポーネントの箱。名前と今の状態を出し、押すと詳細ページに移る。処理が今通っているか直前に通った箱は、背景の色を
 * 替え、そのことを書く。つながりの線は、依存する側の左から出て、つながる先の右に入る（依存先ほど左の列に置くため）。
 */
function ComponentBox({ data }: NodeProps<ComponentNode>) {
  const label = data.state === undefined ? "状態を取得中" : stateLabel(data.state);
  // 箱を選ばせも動かさせもしないので、React Flow は箱の外側に pointer-events: none を付け、押すと下の pane が受け取る。
  // リンクを押せるよう、箱の中だけ pointer-events を戻す。nopan で、箱の上を押したときに図が動かないようにする。
  return (
    <div
      className="nopan"
      data-state={data.state}
      data-position={data.position}
      style={{
        boxSizing: "border-box",
        pointerEvents: "all",
        width: "100%",
        height: "100%",
        border: `2px solid ${stateColors[data.state ?? ""] ?? "#718096"}`,
        borderRadius: 6,
        background: data.position === undefined ? "#fff" : positionBackgrounds[data.position],
      }}
    >
      <Handle type="target" position={Position.Right} isConnectable={false} />
      <Link
        to={`/components/${data.name}`}
        style={{ display: "block", height: "100%", padding: 8, boxSizing: "border-box", textDecoration: "none" }}
      >
        <strong style={{ display: "block" }}>{data.name}</strong>
        <span aria-label={`${data.name} の状態`}>{label}</span>
        {data.position === undefined ? null : (
          <span aria-label={`${data.name} の処理`} style={{ marginLeft: 8, fontSize: 12, color: "#c05621" }}>
            {positionLabels[data.position]}
          </span>
        )}
      </Link>
      <Handle type="source" position={Position.Left} isConnectable={false} />
    </div>
  );
}

const nodeTypes: NodeTypes = { component: ComponentBox };

/**
 * コンポーネントとそのつながりの図。配置は依存の順から決め、利用者には動かさせない。処理が今通っているコンポーネントと、
 * 直前のコンポーネントとのつながりを強調し、通っている関数を図の上に書く。
 */
export function ComponentDiagram({
  components,
  states,
  position,
}: {
  components: readonly Component[];
  states: readonly ComponentState[];
  position: PositionState;
}) {
  const placed = useMemo(() => toNodes(components, states), [components, states]);
  const nodes = useMemo(() => highlightNodes(placed, position), [placed, position]);
  const lines = useMemo(() => toEdges(components), [components]);
  const edges = useMemo(() => highlightEdges(lines, position), [lines, position]);
  return (
    <>
      <PositionCaption position={position} />
      <div aria-label="コンポーネントの図" style={{ height: 420, border: "1px solid #e2e8f0" }}>
        <ReactFlow
          nodes={nodes}
          edges={edges}
          nodeTypes={nodeTypes}
          nodesDraggable={false}
          nodesConnectable={false}
          nodesFocusable={false}
          edgesFocusable={false}
          elementsSelectable={false}
          fitView
        />
      </div>
    </>
  );
}

/** 処理が今通っているコンポーネントと関数。強調が出たり消えたりしても図がずれないよう、通っていなくても行を残す。 */
function PositionCaption({ position: { current } }: { position: PositionState }) {
  return (
    <p aria-label="処理の現在地" style={{ fontSize: 14 }}>
      {current === undefined ? "処理の現在地: なし" : `処理の現在地: ${current.component}`}
      {current === undefined || current.function === "" ? null : (
        <code style={{ marginLeft: 8 }}>{current.function}</code>
      )}
    </p>
  );
}
