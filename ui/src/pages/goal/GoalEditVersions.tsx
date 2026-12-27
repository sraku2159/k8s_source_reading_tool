import { Code, ConnectError } from "@connectrpc/connect";
import { Anchor, Stack, Text, Title } from "@mantine/core";
import { useCallback } from "react";
import { Link } from "react-router";
import { useApi } from "../../api/ApiProvider";
import { readNotice } from "../../api/failure";
import { useFetched } from "../../api/loadable";
import type { ListSourceEditsResponse, Unreadable } from "../../gen/ui/v1/ui_pb";
import { EmptyState } from "../../ui/EmptyState";
import { componentPagePath } from "../component/componentPageLinks";
import { type ComponentVersions, editedComponents, goalVersions } from "../component/editVersions";
import { Loading } from "../../ui/Loading";
import { VersionCard, VersionTraces } from "../component/VersionCard";
import { goalTraceRows } from "./goals";
import { FailureAlert } from "../../ui/FailureAlert";
import { UnreadableNotice } from "../../ui/UnreadableNotice";

const listFailure = (err: unknown) => readNotice("バージョンの一覧", err);

/**
 * ゴールに結んだトレース traceIds で動いた書き換えのバージョン（docs/decisions/0029-source-edit-versions.md の案3）。トレースの
 * 要約（ListTraces）からバージョンを重ねていたコンポーネントを選び、そのコンポーネントのバージョン（ListSourceEdits）からバージョンの中身を引く。
 * まだビルドしていないコンポーネントは、バージョンがないものとして扱う。
 */
export function GoalEditVersions({ traceIds }: { traceIds: readonly string[] }) {
  // トレースがまだないことは、このゴールのトレースの一覧が案内する。
  return traceIds.length === 0 ? null : <VersionsSection traceIds={traceIds} />;
}

function VersionsSection({ traceIds }: { traceIds: readonly string[] }) {
  const { traces, sourceEdits } = useApi();
  const key = traceIds.join(",");
  const fetch = useCallback(
    async (signal: AbortSignal) => {
      const listed = await traces.listTraces({}, { signal });
      const ids = key.split(",");
      const goalTraces = goalTraceRows(ids, listed.traces).flatMap((r) => (r.summary ? [r.summary] : []));
      const lists = await Promise.all(
        editedComponents(goalTraces).map(async (component) => {
          const res = await sourceEdits
            .listSourceEdits({ component }, { signal })
            .catch((err: unknown): Pick<ListSourceEditsResponse, "edits" | "unreadable"> => {
              if (ConnectError.from(err).code === Code.NotFound) {
                return { edits: [], unreadable: [] };
              }
              throw err;
            });
          return [component, res] as const;
        }),
      );
      const resOf = new Map(lists);
      const used = new Set(goalTraces.flatMap((t) => Object.values(t.edits)));
      // 同じソースのコンポーネントは同じバージョンの一覧を返すので、読めないバージョンを ID ごとに1つにする。
      const unreadable = new Map(lists.flatMap(([, res]) => res.unreadable.map((u) => [u.id, u] as const)));
      return {
        components: goalVersions(goalTraces, (c) => resOf.get(c)?.edits ?? []),
        unreadable: [...unreadable.values()].filter((u) => used.has(u.id)),
        unreadableTraces: listed.unreadable.filter((u) => ids.includes(u.id)).length,
      };
    },
    [traces, sourceEdits, key],
  );
  const loaded = useFetched(key, fetch, listFailure);
  return (
    <Stack component="section" aria-labelledby="goal-versions-heading" gap="xs">
      <Title order={2} size="h4" id="goal-versions-heading">
        このゴールのトレースを取ったバージョン
      </Title>
      {loaded.state === "loading" ? (
        <Loading>バージョンの一覧を取得中</Loading>
      ) : loaded.state === "failed" ? (
        <FailureAlert failure={loaded.failure} />
      ) : (
        <ComponentVersionList
          components={loaded.components}
          unreadable={loaded.unreadable}
          unreadableTraces={loaded.unreadableTraces}
        />
      )}
    </Stack>
  );
}

/**
 * コンポーネントごとのバージョン。unreadable は、このゴールのトレースを取ったバージョンのうち、読めないもの。unreadableTraces は、この
 * ゴールのトレースのうち、読めないので、どのバージョンで取ったか分からないものの数。
 */
function ComponentVersionList({
  components,
  unreadable,
  unreadableTraces,
}: {
  components: readonly ComponentVersions[];
  unreadable: readonly Unreadable[];
  unreadableTraces: number;
}) {
  if (components.length === 0 && unreadable.length === 0 && unreadableTraces === 0) {
    return <EmptyState>このゴールのトレースはどれもソースを書き換えずに取ったものです。</EmptyState>;
  }
  return (
    <>
      <UnreadableNotice items={unreadable} />
      {unreadableTraces > 0 ? (
        <Text size="sm">
          このゴールには読めないトレースが {unreadableTraces}{" "}
          件あり、どのバージョンで取ったかは分かりません。ここには、読めたトレースのバージョンだけを出します。
        </Text>
      ) : null}
      {components.map(({ component, versions }) => (
        <Stack key={component} component="section" aria-label={`${component} のバージョン`} gap="xs">
          <Text size="sm" fw={600}>
            {component}{" "}
            <Anchor component={Link} to={componentPagePath(component, "edits")} size="sm" fw={400}>
              すべてのバージョンを見る
            </Anchor>
          </Text>
          {versions.map((v) => (
            <VersionCard key={v.edit.id} edit={v.edit}>
              <VersionTraces traces={v.traces} />
            </VersionCard>
          ))}
        </Stack>
      ))}
    </>
  );
}
