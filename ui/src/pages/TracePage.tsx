import { Outlet, useParams } from "react-router";

/** 1つのトレース。子のページ（ステップ）を表示する。 */
export function TracePage() {
  const { traceId } = useParams();
  return (
    <section>
      <h1>トレース {traceId}</h1>
      <Outlet />
    </section>
  );
}
