import type { SourceSpec } from "../../gen/common/v1/common_pb";
import type { ComponentPreview, DataPreview, DataSourcePreview, GoChoice } from "../../gen/ui/v1/ui_pb";

/** 参照先の指定を短く表す。作業ツリーなら場所を添える。 */
function refText(spec: SourceSpec): string {
  return spec.workingTree ? `作業ツリー（${spec.location}）` : spec.ref;
}

/**
 * 前のビルドと、これから使うバージョン（例: v1.36.0 → v1.35.0）。変わらなければ1つだけ書く。決まらないのは、依存の情報に従う
 * コンポーネント（etcd）で、Kubernetes のソースがまだ手元にないとき。前のビルドがあれば、理由はビルドの見込みに書いてある。
 */
export function describeVersions({ planned, previous }: Pick<ComponentPreview, "planned" | "previous">): string {
  const before = previous === undefined ? undefined : refText(previous);
  if (planned === undefined) {
    return before === undefined
      ? "起動してから決まる（Kubernetes のソースを取り出して読む）"
      : `${before} → 起動してから決まる`;
  }
  const after = refText(planned);
  return before === undefined || before === after ? after : `${before} → ${after}`;
}

/** ビルドするかと、その理由（domain.BuildOutlook と domain.BuildReason の値ごと。settings だけは画面で付ける。withReset）。 */
const buildTexts: Record<string, string> = {
  "build first": "ビルドします。このツールを起動してから、まだビルドしていません。",
  "build changed": "ビルドします。前のビルドと違うバージョンです。",
  "build edited": "ビルドします。重ねていた書き換えを外し、元のソースに戻します。",
  "build failed": "ビルドします。最後のビルドが成功していません。",
  "build working-tree": "ビルドします。作業ツリーは、いつもビルドし直します。",
  "build settings": "ビルドします。変えた起動オプションをデフォルトに戻します。",
  "reuse same": "前のビルドを使います。",
  "undecided moving":
    "起動してから決まります。指定した参照先のコミットを起動のときに調べ、前のビルドと違えばビルドします。",
  "undecided follows":
    "起動してから決まります。Kubernetes のソースを取り出し、build/dependencies.yaml などに書かれたバージョンを使います。",
};

/** コンポーネント1つをビルドするかの説明。知らない値はそのまま出す。 */
export function describeBuild({ build, reason }: Pick<ComponentPreview, "build" | "reason">): string {
  const key = `${build} ${reason}`;
  return buildTexts[key] ?? key;
}

/** 全体のまとめ（例: 2 個をビルドし、3 個は前のビルドを使います。）と、プロセスの扱い。何もビルドしないなら、ビルドの成否には触れない。 */
export function summarizeStart(components: readonly ComponentPreview[]): { build: string; process: string } {
  const count = (build: string) => components.filter((c) => c.build === build).length;
  const parts = [
    { n: count("build"), text: "個をビルドします" },
    { n: count("reuse"), text: "個は前のビルドを使います" },
    { n: count("undecided"), text: "個は、ビルドするかが起動してから決まります" },
  ].filter(({ n }) => n > 0);
  const running = components.filter((c) => c.running).length;
  const builds = count("reuse") < components.length;
  const afterBuild = builds ? "ビルドがすべて成功したら、" : "";
  return {
    build: parts.map(({ n, text }) => `${n} ${text}。`).join(""),
    process:
      running > 0
        ? `${afterBuild}動いている ${running} 個のプロセスを止めて、${components.length} 個すべてを起動し直します。${builds ? "ビルドに失敗したら、いまのクラスタは動いたままです。" : ""}`
        : `いま動いているプロセスはありません。${afterBuild}${components.length} 個を起動します。`,
  };
}

/** ソースに書かれた Go の代わりに、別の Go でビルドするコンポーネントのまとまり。 */
export interface GoReplacement {
  text: string;
  reason: string;
}

/**
 * ビルドに使う Go のうち、知らせるもの。replaced は、ソースに書かれたものと違う Go を使うもの（同じ置き換えは1つにまとめる）、
 * undecided は、起動してソースを取り出すまで Go が決まらないコンポーネント。前のビルドを使うものは、ビルドしないので入れない。
 */
export function summarizeGo(components: readonly ComponentPreview[]): {
  replaced: GoReplacement[];
  undecided: string[];
} {
  const built = components.filter((c) => c.build !== "reuse");
  const groups = new Map<string, { go: GoChoice; names: string[] }>();
  for (const { component, go } of built) {
    if (go === undefined || go.version === go.declared) continue;
    const key = JSON.stringify([go.version, go.declared, go.reason]);
    groups.set(key, { go, names: [...(groups.get(key)?.names ?? []), component] });
  }
  return {
    replaced: [...groups.values()].map(({ go, names }) => ({
      text: `${names.join("、")} は、ソースに書かれた Go ${go.declared} の代わりに、Go ${go.version} でビルドします。`,
      reason: go.reason,
    })),
    undecided: built.filter((c) => c.go === undefined).map((c) => c.component),
  };
}

/** 書いたバージョンの表し方。作業ツリーで参照先の名前がなければ、コミットの先頭を書く。 */
function writtenBy({ newestRef, newestCommit }: DataSourcePreview): string {
  return newestRef || `コミット ${newestCommit.slice(0, 12)}`;
}

/** データに書いたソース1つの、書いたバージョンと開くバージョンの説明。warn は、古いバージョンで開くこと。 */
export function describeDataSource(s: DataSourcePreview): { text: string; warn: boolean } {
  const written = `${s.source} ${writtenBy(s)} が書いたデータを`;
  if (s.planned === undefined) {
    return { text: `${written}、起動してから決まるバージョンの ${s.source} で開きます。`, warn: false };
  }
  const planned = refText(s.planned);
  switch (s.order) {
    case "older":
      return {
        text: `${written}、それより古い ${planned} で開きます。新しいバージョンが書いた形式を読めず、起動や処理に失敗することがあります。`,
        warn: true,
      };
    case "not-older":
      return { text: `${written} ${planned} で開きます。`, warn: false };
    default:
      return {
        text: `${written} ${planned} で開きます。リリースのタグ（v1.36.0 の形）でないので、どちらが新しいかは比べられません。`,
        warn: false,
      };
  }
}

/** データに書いたバージョンと違うか、まだ決まらないバージョンで開くか。 */
function opensAnotherVersion(s: DataSourcePreview): boolean {
  return s.planned === undefined || refText(s.planned) !== writtenBy(s);
}

/**
 * データに書いたソースのうち、違うバージョンで開くもの（まだ決まらないものを含む）の名前。etcd のデータには、etcd のほかに
 * kube-apiserver も書く（kubernetes のソース）ので、etcd だけとは限らない。
 */
export function changedDataSources(data: readonly DataPreview[]): string[] {
  return [
    ...new Set(
      data
        .flatMap((d) => d.sources)
        .filter(opensAnotherVersion)
        .map((s) => s.source),
    ),
  ];
}

/**
 * 残っているデータを、書いたものと違うバージョンで開くときに、起きうること。older は、古いバージョンで開くので読めないかもしれない。
 * newer は、新しいバージョンで開くので、そのあと前のバージョンに戻せなくなるかもしれない（etcd 3.7 で開いたデータは、3.6 では起動
 * できない）。either は、どちらになるかが分からない（起動してから決まる、比べられない、どのバージョンが書いたかの記録がない）。同じ
 * バージョンで開くなら undefined。
 */
export function dataRisk(data: readonly DataPreview[]): "older" | "newer" | "either" | undefined {
  const sources = data.flatMap((d) => d.sources);
  if (sources.some((s) => s.order === "older")) {
    return "older";
  }
  const changed = sources.filter(opensAnotherVersion);
  if (changed.some((s) => s.order !== "not-older") || data.some((d) => d.sources.length === 0 && d.incomplete)) {
    return "either";
  }
  return changed.length > 0 ? "newer" : undefined;
}

/** 手元になく、起動のときに取り出すソースの知らせ。同じバージョンは1つにまとめる。どれも手元にあるか、分からなければ undefined。 */
export function describeNotLocal(components: readonly ComponentPreview[]): string | undefined {
  const refs = [...new Set(components.flatMap((c) => (c.notLocal && c.planned ? [refText(c.planned)] : [])))];
  return refs.length === 0
    ? undefined
    : `${refs.join("、")} のソースは手元にありません。起動すると、リポジトリ（GitHub など）から取り出します。つながらないと、ここで起動に失敗します。いま動いているクラスタは、そのまま残ります。`;
}
