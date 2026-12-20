import { findState } from "../../cluster/componentState";
import type { Component, ComponentState } from "../../gen/ui/v1/ui_pb";
import type { PositionState } from "./currentPosition";
import { nodePosition, type NodePosition } from "./flow";

/**
 * 全体図で要約を出すコンポーネントを持つ、URL のクエリの名前。パネルを開いたまま再読み込みしても、URL を渡しても、
 * 同じコンポーネントの要約を開く（docs/decisions/0023-goal-driven-reading.md の「URL は状態を表す」）。
 */
export const summaryParam = "component";

/** コンポーネント name の要約を開く、全体図からの相対の URL（クエリだけ）。 */
export function summarySearch(name: string): string {
  return `?${new URLSearchParams({ [summaryParam]: name }).toString()}`;
}

/** つながりの1本。name は相手のコンポーネント、label はつながりに添える説明（なければ空）。 */
export interface Neighbor {
  name: string;
  label: string;
}

/**
 * 全体図の右のパネルに出す、1つのコンポーネントの要約。state は、まだ状態が届いていなければ undefined。
 * outgoing はこのコンポーネントからつながる先、incoming はこのコンポーネントへつながる元。position は、処理が今
 * 通っているか直前に通ったときの役割で、function は通っている関数（current のときだけ。分からなければ空）。
 */
export interface ComponentSummary {
  name: string;
  state?: ComponentState;
  dependsOn: readonly string[];
  outgoing: readonly Neighbor[];
  incoming: readonly Neighbor[];
  position?: NodePosition;
  function: string;
}

/**
 * name の要約を、全体図に描いたコンポーネント、今の状態、処理の位置から作る。全体図にないコンポーネントなら undefined。
 * つながりは全体図の線と同じく、知らないコンポーネントへのものを除く。
 */
export function summarize(
  name: string,
  components: readonly Component[],
  states: readonly ComponentState[],
  position: PositionState,
): ComponentSummary | undefined {
  const self = components.find((c) => c.name === name);
  if (self === undefined) {
    return undefined;
  }
  const names = new Set(components.map((c) => c.name));
  const outgoing = self.connections
    .filter((conn) => names.has(conn.to))
    .map((conn) => ({ name: conn.to, label: conn.label }));
  const incoming = components.flatMap((c) =>
    c.connections.filter((conn) => conn.to === name).map((conn) => ({ name: c.name, label: conn.label })),
  );
  const role = nodePosition(name, position);
  return {
    name,
    state: findState(states, name),
    dependsOn: self.dependsOn.filter((d) => names.has(d)),
    outgoing: uniqueLinks(outgoing),
    incoming: uniqueLinks(incoming),
    position: role,
    function: role === "current" ? (position.current?.function ?? "") : "",
  };
}

/** 同じ相手への2本目のつながりを除く（全体図も同じつながりの2本目は描かない）。 */
function uniqueLinks(links: readonly Neighbor[]): Neighbor[] {
  const seen = new Set<string>();
  return links.filter((l) => {
    if (seen.has(l.name)) {
      return false;
    }
    seen.add(l.name);
    return true;
  });
}
