import { useEffect, useState } from "react";
import { useParams } from "react-router";
import { useApi, useEvents } from "../../api/ApiProvider";
import type { SourceSpec } from "../../gen/common/v1/common_pb";
import type { ComponentSource, PreparedSource } from "../../gen/ui/v1/ui_pb";

/** 参照先の決め方の表示名（domain.SourceRule）。 */
const ruleLabels: Record<string, string> = { pinned: "指定", followed: "依存に従う" };

/** 参照先の指定を1行で表す。 */
export function describeSpec(spec: SourceSpec | undefined): string {
  if (!spec) {
    return "";
  }
  const ref = spec.workingTree ? "手元の作業ツリー" : spec.ref;
  return ref ? `${spec.location} ${ref}` : spec.location;
}

type Loaded = { kind: "loading" } | { kind: "error"; message: string } | { kind: "loaded"; source?: PreparedSource };

/** sources の中から component のソースを選ぶ。 */
export function pickSource(sources: readonly ComponentSource[], component: string): PreparedSource | undefined {
  return sources.find((s) => s.component === component)?.source;
}

/**
 * コンポーネントの参照先と、その参照先を選んだ根拠のページ。「指定」で依存の情報と違う版を使っているときは
 * その違いを出す。起動の手順が終わるたびに取り直す（起動し直すと参照先が変わるため）。
 */
export function SourcePage() {
  const { component = "" } = useParams();
  const { cluster } = useApi();
  const [loaded, setLoaded] = useState<Loaded>({ kind: "loading" });
  const [version, setVersion] = useState(0);

  useEffect(() => {
    const controller = new AbortController();
    cluster.listSources({}, { signal: controller.signal }).then(
      (res) => setLoaded({ kind: "loaded", source: pickSource(res.sources, component) }),
      (err: unknown) => {
        if (!controller.signal.aborted) {
          setLoaded({ kind: "error", message: err instanceof Error ? err.message : String(err) });
        }
      },
    );
    return () => controller.abort();
  }, [cluster, component, version]);
  useEvents("cluster-progress", (p) => {
    if (p.status === "succeeded" || p.status === "failed") {
      setVersion((v) => v + 1);
    }
  });

  switch (loaded.kind) {
    case "loading":
      return <p>参照先を取得中</p>;
    case "error":
      return <p role="alert">参照先を読めませんでした: {loaded.message}</p>;
    case "loaded":
      return loaded.source ? (
        <SourceView source={loaded.source} />
      ) : (
        <p>まだビルドしていないので、参照先はありません。クラスタを起動すると表示されます。</p>
      );
  }
}

function SourceView({ source }: { source: PreparedSource }) {
  const resolved = source.build?.resolved;
  const dep = source.dependency;
  return (
    <section aria-label="参照先">
      <h2>参照先</h2>
      <dl>
        <dt>ソース</dt>
        <dd>{source.name}</dd>
        <dt>決め方</dt>
        <dd>{ruleLabels[source.rule] ?? source.rule}</dd>
        <dt>参照先</dt>
        <dd>{describeSpec(resolved?.spec)}</dd>
        <dt>コミット</dt>
        <dd>
          {resolved?.commit}
          {resolved?.dirty ? "（コミットしていない変更あり）" : ""}
        </dd>
        <dt>Go の版</dt>
        <dd>{source.build?.goVersion}</dd>
      </dl>
      {dep ? (
        <>
          <h3>根拠</h3>
          <p aria-label="根拠">
            {dep.from} の {dep.version?.file}:{String(dep.version?.line ?? "")} にある {dep.version?.name} の版{" "}
            {dep.version?.version}（{dep.from} のコミット {dep.fromCommit}）
          </p>
          {dep.checkError ? <p role="alert">依存の情報を読めませんでした: {dep.checkError}</p> : null}
          {dep.differs ? (
            <p role="alert" aria-label="依存の情報との違い">
              依存の情報では {describeSpec(dep.expected)} ですが、{describeSpec(resolved?.spec)} を使っています。
            </p>
          ) : null}
        </>
      ) : null}
    </section>
  );
}
