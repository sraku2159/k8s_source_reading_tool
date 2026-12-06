import { Outlet, useParams } from "react-router";

/** コンポーネントの詳細。子のページ（設定値、ログなど）を表示する。 */
export function ComponentPage() {
  const { component } = useParams();
  return (
    <section>
      <h1>{component}</h1>
      <Outlet />
    </section>
  );
}
