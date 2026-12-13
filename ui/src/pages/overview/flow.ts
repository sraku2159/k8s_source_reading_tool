import { MarkerType, type Edge, type Node } from "@xyflow/react";
import { findState } from "../../cluster/componentState";
import type { Component, ComponentState } from "../../gen/ui/v1/ui_pb";
import { layoutComponents } from "./layout";

/** 全体図のコンポーネントの箱に渡すもの。state は、まだ状態が届いていなければ undefined。 */
export type ComponentNodeData = { name: string; state?: string };

/** 全体図のコンポーネントの箱。 */
export type ComponentNode = Node<ComponentNodeData, "component">;

/** 箱の大きさと、列と行の間隔（px）。大きさを決めておくと、測る前から箱を描ける。 */
export const nodeWidth = 200;
export const nodeHeight = 64;
const columnGap = 280;
const rowGap = 110;

/** コンポーネントを、依存の順の配置と今の状態を持つ箱にする。 */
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
