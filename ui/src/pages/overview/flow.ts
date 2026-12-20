import { MarkerType, type Edge, type Node } from "@xyflow/react";
import { findState } from "../../cluster/componentState";
import type { Component, ComponentState } from "../../gen/ui/v1/ui_pb";
import type { PositionState } from "./currentPosition";
import { layoutComponents } from "./layout";

/** 処理の位置から見たノードの役割。current は今通っているノード、previous はその前に通ったノード。 */
export type NodePosition = "current" | "previous";

/**
 * 全体図のコンポーネントのノードに渡すもの。state は、まだ状態が届いていなければ undefined。position は、処理が今
 * 通っているか直前に通ったノードなら、その役割。
 */
export type ComponentNodeData = { name: string; state?: string; position?: NodePosition };

/** 全体図のコンポーネントのノード。 */
export type ComponentNode = Node<ComponentNodeData, "component">;

/** ノードの大きさと、列と行の間隔（px）。大きさを決めておくと、測る前からノードを描ける。中身は約60px なので、上下に余白が残る高さにする。 */
export const nodeWidth = 200;
export const nodeHeight = 76;
const columnGap = 280;
const rowGap = 110;

/** コンポーネントを、依存の順の配置と今の状態を持つノードにする。 */
export function toNodes(components: readonly Component[], states: readonly ComponentState[]): ComponentNode[] {
  return layoutComponents(components).map((cell) => ({
    id: cell.name,
    type: "component",
    position: { x: cell.column * columnGap, y: cell.row * rowGap },
    width: nodeWidth,
    height: nodeHeight,
    data: { name: cell.name, state: findState(states, cell.name)?.state },
  }));
}

/**
 * コンポーネントのつながりを線にする。線はつながる元（依存する側）からつながる先へ引く。
 * 知らないコンポーネントへのつながりと、同じつながりの2本目は描かない。
 */
export function toEdges(components: readonly Component[]): Edge[] {
  const names = new Set(components.map((c) => c.name));
  const edges = new Map<string, Edge>();
  for (const c of components) {
    for (const conn of c.connections) {
      const id = `${c.name}->${conn.to}`;
      if (names.has(conn.to) && !edges.has(id)) {
        edges.set(id, {
          id,
          source: c.name,
          target: conn.to,
          label: conn.label || undefined,
          markerEnd: { type: MarkerType.ArrowClosed },
        });
      }
    }
  }
  return [...edges.values()];
}

/** 処理の位置にあたるノードに、その役割を付けた新しいノードの一覧を返す。 */
export function highlightNodes(nodes: readonly ComponentNode[], position: PositionState): ComponentNode[] {
  return nodes.map((n) => {
    const role = nodePosition(n.id, position);
    return role === undefined ? n : { ...n, data: { ...n.data, position: role } };
  });
}

/** name のノードが、処理の位置から見てどの役割か。どちらでもなければ undefined。 */
export function nodePosition(name: string, { current, previous }: PositionState): NodePosition | undefined {
  if (current?.component === name) {
    return "current";
  }
  return previous === name ? "previous" : undefined;
}

/** 処理が通ったつながりの線の見た目。 */
const passedEdgeStyle = { stroke: "var(--mantine-color-flow-filled)", strokeWidth: 3 };

/** 処理が通っているつながりの線の種類の名前。図はこの種類の線を、点が流れる線で描く（PassingEdge）。 */
export const passingEdgeType = "passing";

/**
 * 処理が線を流れる向き。forward は線を引いた向き（つながる元からつながる先）、backward はその逆。
 * 処理は直前のコンポーネントから今のコンポーネントへ流れるので、線の元が直前のコンポーネントなら forward にする。
 */
export type FlowDirection = "forward" | "backward";

/** 処理が通っているつながりの線に付けるもの。 */
export type PassingEdgeData = { passed: true; direction: FlowDirection };

/** 直前のコンポーネント previous から処理が来たとき、線 edge の上を処理が流れる向きを返す。 */
export function flowDirection(edge: Pick<Edge, "source">, previous: string): FlowDirection {
  return edge.source === previous ? "forward" : "backward";
}

/**
 * 直前に通ったコンポーネントと今のコンポーネントを結ぶ線を強調した、新しい線の一覧を返す。線の向きは問わない
 * （つながりは依存する側から引くが、処理はどちら向きにも流れる。たとえば watch で kube-apiserver から
 * kube-scheduler へ届く処理は、kube-scheduler から kube-apiserver への線を通る）。両向きの線があれば両方を強調する。
 * 強調した線には、処理が流れる向きを付け、点が流れる線の種類にする。
 */
export function highlightEdges(edges: readonly Edge[], { current, previous }: PositionState): Edge[] {
  if (current === undefined || previous === undefined) {
    return [...edges];
  }
  const ends = new Set([current.component, previous]);
  return edges.map((e) =>
    ends.has(e.source) && ends.has(e.target) && e.source !== e.target
      ? {
          ...e,
          type: passingEdgeType,
          className: "passed",
          style: passedEdgeStyle,
          data: { ...e.data, passed: true, direction: flowDirection(e, previous) } satisfies PassingEdgeData,
        }
      : e,
  );
}
