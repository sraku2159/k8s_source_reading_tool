import { Link, NavLink, Outlet, useParams } from "react-router";
import { findState, stateLabel } from "../cluster/componentState";
import { useComponentStates } from "../cluster/useComponentStates";

/** コンポーネントの詳細。今の状態と、子のページ（設定値、feature gate、参照先など）への移動を出し、子のページを表示する。 */
export function ComponentPage() {
  const { component = "" } = useParams();
  const { states, error } = useComponentStates();
  const state = findState(states, component);
  return (
    <section>
      <h1>{component}</h1>
      <p aria-label="状態">{state ? stateLabel(state.state) : "状態を取得中"}</p>
      {state?.buildError ? (
        <p role="alert" aria-label="ビルドの失敗">
          ビルドに失敗しました: {state.buildError} <Link to="logs?kind=build">ビルドのログを見る</Link>
        </p>
      ) : null}
      {error ? <p role="alert">状態を読めませんでした: {error}</p> : null}
      <nav aria-label="コンポーネントのページ">
        <NavLink to="." end>
          設定値
        </NavLink>{" "}
        <NavLink to="feature-gates">feature gate</NavLink> <NavLink to="source">参照先</NavLink>{" "}
        <NavLink to="code">ソースコード</NavLink> <NavLink to="probes">観測する箇所</NavLink>{" "}
        <NavLink to="logs">ログ</NavLink>
      </nav>
      <Outlet />
    </section>
  );
}
