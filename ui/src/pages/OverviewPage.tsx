import { useComponentStates } from "../cluster/useComponentStates";
import { ClusterControls } from "./overview/ClusterControls";
import { ComponentDiagram } from "./overview/ComponentDiagram";
import { useComponentList, type ComponentList } from "./overview/useComponentList";
import type { ComponentState } from "../gen/ui/v1/ui_pb";

/**
 * 全体図。クラスタの操作と手順の進み具合、コンポーネントとそのつながりの図を出す。図の各コンポーネントには
 * 今の状態を出し、押すと詳細ページに移る。
 */
export function OverviewPage() {
  const list = useComponentList();
  const { states, error } = useComponentStates();
  return (
    <section>
      <h1>全体図</h1>
      <ClusterControls />
      {error ? <p role="alert">状態を読めませんでした: {error}</p> : null}
      <Diagram list={list} states={states} />
    </section>
  );
}

function Diagram({ list, states }: { list: ComponentList; states: ComponentState[] }) {
  switch (list.kind) {
    case "loading":
      return <p>コンポーネントを取得中</p>;
    case "error":
      return <p role="alert">コンポーネントを読めませんでした: {list.message}</p>;
    case "loaded":
      return list.components.length > 0 ? (
        <ComponentDiagram components={list.components} states={states} />
      ) : (
        <p>コンポーネントがありません。</p>
      );
  }
}
