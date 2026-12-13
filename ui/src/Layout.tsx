import { Link, Outlet, useMatches, type Params } from "react-router";

interface CrumbHandle {
  crumb: (params: Params) => string;
}

function hasCrumb(handle: unknown): handle is CrumbHandle {
  return typeof (handle as CrumbHandle | undefined)?.crumb === "function";
}

/** パンくず。表示しているページまでの経路を、ルートの定義の crumb で並べる。 */
export function Breadcrumbs() {
  const matches = useMatches().filter((m) => hasCrumb(m.handle));
  // index のルートは親と同じ URL なので、同じ URL のうち最後のものだけを出す。
  const crumbs = matches.filter((m, i) => matches[i + 1]?.pathname !== m.pathname);
  return (
    <nav aria-label="パンくず">
      <ol>
        {crumbs.map((m, i) => {
          const label = (m.handle as CrumbHandle).crumb(m.params);
          return (
            <li key={m.id}>
              {i === crumbs.length - 1 ? (
                <span aria-current="page">{label}</span>
              ) : (
                <Link to={m.pathname}>{label}</Link>
              )}
            </li>
          );
        })}
      </ol>
    </nav>
  );
}

/** すべてのページの外枠。 */
export function Layout() {
  return (
    <>
      <header>
        <Link to="/">kaidoku-dev</Link>
        <Link to="/submit">データの送信</Link>
        <Link to="/traces">トレース</Link>
        <Link to="/snapshots">スナップショット</Link>
        <Link to="/breakpoints">ブレークポイント</Link>
        <Link to="/detailed-functions">詳しく記録する関数</Link>
      </header>
      <Breadcrumbs />
      <main>
        <Outlet />
      </main>
    </>
  );
}
