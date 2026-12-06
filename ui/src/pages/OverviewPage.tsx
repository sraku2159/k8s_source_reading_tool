import { Link } from "react-router";

const components = ["etcd", "kube-apiserver", "kube-controller-manager", "kube-scheduler"];

/** 全体図。コンポーネントとそのつながりを表示する（骨組みでは一覧だけ）。 */
export function OverviewPage() {
  return (
    <section>
      <h1>全体図</h1>
      <ul>
        {components.map((c) => (
          <li key={c}>
            <Link to={`/components/${c}`}>{c}</Link>
          </li>
        ))}
      </ul>
    </section>
  );
}
