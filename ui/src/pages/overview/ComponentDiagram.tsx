import { Handle, Position, ReactFlow, type NodeProps, type NodeTypes } from "@xyflow/react";
import "@xyflow/react/dist/style.css";
import { useMemo } from "react";
import { Link } from "react-router";
import { stateLabel } from "../../cluster/componentState";
import type { Component, ComponentState } from "../../gen/ui/v1/ui_pb";
import { toEdges, toNodes, type ComponentNode } from "./flow";

/** 状態ごとの箱の枠の色。知らない状態は既定の色にする。 */
const stateColors: Record<string, string> = {
  building: "#b7791f",
  initializing: "#2b6cb0",
  running: "#2f855a",
  "shutting-down": "#6b46c1",
  failed: "#c53030",
};

/**
 * コンポーネントの箱。名前と今の状態を出し、押すと詳細ページに移る。つながりの線は、依存する側の左から出て、
 * つながる先の右に入る（依存先ほど左の列に置くため）。
 */
function ComponentBox({ data }: NodeProps<ComponentNode>) {
  const label = data.state === undefined ? "状態を取得中" : stateLabel(data.state);
  return (
    <div
      data-state={data.state}
      style={{
        boxSizing: "border-box",
        width: "100%",
        height: "100%",
        border: `2px solid ${stateColors[data.state ?? ""] ?? "#718096"}`,
        borderRadius: 6,
        background: "#fff",
      }}
    >
      <Handle type="target" position={Position.Right} isConnectable={false} />
      <Link
        to={`/components/${data.name}`}
        style={{ display: "block", height: "100%", padding: 8, boxSizing: "border-box", textDecoration: "none" }}
      >
        <strong style={{ display: "block" }}>{data.name}</strong>
        <span aria-label={`${data.name} の状態`}>{label}</span>
      </Link>
      <Handle type="source" position={Position.Left} isConnectable={false} />
    </div>
  );
}

const nodeTypes: NodeTypes = { component: ComponentBox };

/** コンポーネントとそのつながりの図。配置は依存の順から決め、利用者には動かさせない。 */
export function ComponentDiagram({
  components,
  states,
}: {
  components: readonly Component[];
  states: readonly ComponentState[];
}) {
  const nodes = useMemo(() => toNodes(components, states), [components, states]);
  const edges = useMemo(() => toEdges(components), [components]);
  return (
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
  );
}
