import { Alert, Paper, Stack, Text, Title } from "@mantine/core";
import type { CSSProperties, ReactNode } from "react";
import { useParams } from "react-router";
import type { SourceSpec } from "../../gen/common/v1/common_pb";
import type { PreparedSource } from "../../gen/ui/v1/ui_pb";
import { EmptyState } from "../../ui/EmptyState";
import { Loading } from "../../ui/Loading";
import { useComponentSource } from "./useComponentSource";
import { FailureAlert } from "../../ui/FailureAlert";
import { unexplainedNotice } from "../../api/failure";

/** 参照先の決め方の表示名（domain.SourceRule）。 */
const ruleLabels: Record<string, string> = {
  pinned: "指定",
  followed: "依存に従う",
  "component-pinned": "指定（このコンポーネントだけ）",
};

/** 参照先の指定を1行で表す。 */
export function describeSpec(spec: SourceSpec | undefined): string {
  if (!spec) {
    return "";
  }
  const ref = spec.workingTree ? "手元の作業ツリー" : spec.ref;
  return ref ? `${spec.location} ${ref}` : spec.location;
}

/**
 * コンポーネントの参照先と、その参照先を選んだ根拠のページ。「指定」で依存の情報と違うバージョンを使っているときは
 * その違いを出す。
 */
export function SourcePage() {
  const { component = "" } = useParams();
  const loaded = useComponentSource(component);

  switch (loaded.state) {
    case "loading":
      return <Loading>参照先を取得中</Loading>;
    case "failed":
      return <FailureAlert failure={loaded.failure} />;
    case "loaded":
      return loaded.source ? (
        <SourceView source={loaded.source} />
      ) : (
        <EmptyState kind="reason">
          まだビルドしていないので、参照先はありません。クラスタを起動すると表示されます。
        </EmptyState>
      );
  }
}

/** 項目名と値を2列に並べる dl の見た目。 */
const factsStyle: CSSProperties = {
  display: "grid",
  gridTemplateColumns: "max-content 1fr",
  columnGap: "var(--mantine-spacing-md)",
  rowGap: "var(--mantine-spacing-xs)",
  margin: 0,
  fontSize: "var(--mantine-font-size-sm)",
};

/** dl の1項目。値はパスやコミットのように長いので、折り返せるようにする。 */
function Fact({ term, children }: { term: string; children: ReactNode }) {
  return (
    <>
      <dt style={{ color: "var(--mantine-color-dimmed)" }}>{term}</dt>
      <dd style={{ margin: 0, overflowWrap: "anywhere" }}>{children}</dd>
    </>
  );
}

function SourceView({ source }: { source: PreparedSource }) {
  const resolved = source.build?.resolved;
  const dep = source.dependency;
  return (
    <Stack component="section" aria-label="参照先" gap="sm">
      <Title order={2} size="h3">
        参照先
      </Title>
      <Paper withBorder p="sm" radius="sm">
        <dl style={factsStyle}>
          <Fact term="ソース">{source.name}</Fact>
          <Fact term="決め方">{ruleLabels[source.rule] ?? source.rule}</Fact>
          <Fact term="参照先">
            <Text component="span" ff="monospace" size="sm">
              {describeSpec(resolved?.spec)}
            </Text>
          </Fact>
          <Fact term="コミット">
            <Text component="span" ff="monospace" size="sm">
              {resolved?.commit}
            </Text>
            {resolved?.dirty ? "（コミットしていない変更あり）" : ""}
          </Fact>
          <Fact term="Go のバージョン">{source.build?.goVersion}</Fact>
        </dl>
      </Paper>
      {dep ? (
        <Paper withBorder p="sm" radius="sm">
          <Stack gap="xs">
            <Title order={3} size="h4">
              根拠
            </Title>
            <Text size="sm" aria-label="根拠" style={{ overflowWrap: "anywhere" }}>
              {dep.from} の {dep.version?.file}:{String(dep.version?.line ?? "")} にある {dep.version?.name}{" "}
              のバージョン {dep.version?.version}（{dep.from} のコミット {dep.fromCommit}）
            </Text>
            {dep.checkError ? (
              <FailureAlert failure={unexplainedNotice("依存の情報を読めませんでした", dep.checkError)} />
            ) : null}
            {dep.differs ? (
              <Alert color="danger" aria-label="依存の情報との違い">
                依存の情報では {describeSpec(dep.expected)} ですが、{describeSpec(resolved?.spec)} を使っています。
              </Alert>
            ) : null}
          </Stack>
        </Paper>
      ) : null}
    </Stack>
  );
}
