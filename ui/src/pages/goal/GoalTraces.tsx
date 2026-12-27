import { Anchor, Badge, Code, Group, Stack, Text, Title } from "@mantine/core";
import { useCallback } from "react";
import { Link } from "react-router";
import { useApi } from "../../api/ApiProvider";
import { useFetched } from "../../api/loadable";
import type { TraceSummary, Unreadable } from "../../gen/ui/v1/ui_pb";
import { EmptyState } from "../../ui/EmptyState";
import { Loading } from "../../ui/Loading";
import { operationLabel, traceLabel, traceUrl } from "../trace/traceList";
import { formatDateTime } from "../../api/timestamp";
import { describeGoalError, goalTraceRows } from "./goals";
import { FailureAlert } from "../../ui/FailureAlert";
import { UnreadableNotice } from "../../ui/UnreadableNotice";

const listFailure = (err: unknown) => describeGoalError("トレースの一覧の取得", err);

/**
 * ゴールのトレースの一覧（docs/decisions/0031-goal-store.md の「トレースをゴールに結ぶ」）。ゴールのページから YAML を送って
 * 記録したトレースを、足した順に出す。送ったオブジェクトと時刻は、トレースの一覧（ListTraces）から引く。
 */
export function GoalTraces({ traceIds }: { traceIds: readonly string[] }) {
  return (
    <Stack component="section" aria-labelledby="goal-traces-heading" gap="xs">
      <Title order={2} size="h4" id="goal-traces-heading">
        このゴールのトレース
      </Title>
      {traceIds.length === 0 ? (
        <EmptyState>
          まだありません。「このゴールの YAML を送る」から送ると、記録したトレースがここに入ります。
        </EmptyState>
      ) : (
        <TraceRows traceIds={traceIds} />
      )}
    </Stack>
  );
}

function TraceRows({ traceIds }: { traceIds: readonly string[] }) {
  const { traces } = useApi();
  const fetch = useCallback(
    (signal: AbortSignal) =>
      traces.listTraces({}, { signal }).then((res) => ({ summaries: res.traces, unreadable: res.unreadable })),
    [traces],
  );
  const list = useFetched("all", fetch, listFailure);
  switch (list.state) {
    case "loading":
      return <Loading>トレースの一覧を取得中</Loading>;
    case "failed":
      return <FailureAlert failure={list.failure} />;
    case "loaded":
      return (
        <LoadedRows
          traceIds={traceIds}
          summaries={list.summaries}
          unreadable={list.unreadable.filter((u) => traceIds.includes(u.id))}
        />
      );
  }
}

/** 結んだトレースの行。unreadable は、結んだトレースのうち読めないもの。 */
function LoadedRows({
  traceIds,
  summaries,
  unreadable,
}: {
  traceIds: readonly string[];
  summaries: readonly TraceSummary[];
  unreadable: readonly Unreadable[];
}) {
  return (
    <>
      <UnreadableNotice items={unreadable} />
      <Stack component="ol" aria-label="このゴールのトレース" gap={4} m={0} p={0} style={{ listStyle: "none" }}>
        {goalTraceRows(traceIds, summaries).map((row) => (
          <TraceRow
            key={row.id}
            id={row.id}
            summary={row.summary}
            missing={unreadable.some((u) => u.id === row.id) ? "トレースを読めません" : "トレースが見つかりません"}
          />
        ))}
      </Stack>
    </>
  );
}

/** 1つのトレースの行。missing は、summary がない理由。 */
function TraceRow({ id, summary, missing }: { id: string; summary: TraceSummary | undefined; missing: string }) {
  if (!summary) {
    return (
      <Group component="li" gap="sm">
        <Code>{id}</Code>
        <Text size="sm" c="dimmed">
          {missing}
        </Text>
      </Group>
    );
  }
  const op = operationLabel(summary.object?.operation);
  return (
    <Group component="li" gap="sm" wrap="wrap">
      <Anchor component={Link} to={traceUrl(id)} size="sm" style={{ overflowWrap: "anywhere" }}>
        {traceLabel(summary)}
      </Anchor>
      {op ? <Text size="sm">{op}</Text> : null}
      <Text size="sm" c="dimmed">
        <time>{formatDateTime(summary.startedAt)}</time>
      </Text>
      {summary.finished ? null : (
        <Badge variant="light" size="sm">
          記録の途中
        </Badge>
      )}
      {summary.interrupted ? (
        <Badge variant="light" size="sm" color="warning">
          途中で終了
        </Badge>
      ) : null}
      {summary.submitFailed ? (
        <Badge variant="light" size="sm" color="danger">
          送信に失敗
        </Badge>
      ) : null}
    </Group>
  );
}
